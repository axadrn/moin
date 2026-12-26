package provider

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

const scalewayBaseURL = "https://api.scaleway.com"

var scalewayPlaces = []Place{
	{ID: "fr-par-1", Name: "Paris 1, FR"},
	{ID: "fr-par-2", Name: "Paris 2, FR"},
	{ID: "fr-par-3", Name: "Paris 3, FR"},
	{ID: "nl-ams-1", Name: "Amsterdam 1, NL"},
	{ID: "nl-ams-2", Name: "Amsterdam 2, NL"},
	{ID: "nl-ams-3", Name: "Amsterdam 3, NL"},
	{ID: "pl-waw-1", Name: "Warsaw 1, PL"},
	{ID: "pl-waw-2", Name: "Warsaw 2, PL"},
	{ID: "pl-waw-3", Name: "Warsaw 3, PL"},
}

type scaleway struct {
	token     string
	baseURL   string
	projectID string
}

func (s *scaleway) do(ctx context.Context, method, path string, in, out any) error {
	return doJSON(ctx, method, s.baseURL+path, map[string]string{"X-Auth-Token": s.token}, in, out)
}

func (s *scaleway) project(ctx context.Context) (string, error) {
	if s.projectID != "" {
		return s.projectID, nil
	}
	fallback := ""
	seen := 0
	for page := 1; page <= maxPages; page++ {
		var resp struct {
			Projects []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"projects"`
			TotalCount int `json:"total_count"`
		}
		path := fmt.Sprintf("/account/v3/projects?page=%d&page_size=100", page)
		if err := s.do(ctx, "GET", path, nil, &resp); err != nil {
			return "", err
		}
		for _, p := range resp.Projects {
			if p.ID == "" {
				continue
			}
			if p.Name == "default" {
				s.projectID = p.ID
				return s.projectID, nil
			}
			if fallback == "" {
				fallback = p.ID
			}
		}
		seen += len(resp.Projects)
		if len(resp.Projects) == 0 || seen >= resp.TotalCount {
			break
		}
	}
	if fallback == "" {
		return "", errors.New("no Scaleway project found for this token")
	}
	s.projectID = fallback
	return s.projectID, nil
}

func (s *scaleway) Places(ctx context.Context) ([]Place, error) {
	if _, err := s.project(ctx); err != nil {
		return nil, err
	}
	return slices.Clone(scalewayPlaces), nil
}

type scalewayServerSpec struct {
	NCPUs             int     `json:"ncpus"`
	RAM               int64   `json:"ram"`
	MonthlyPrice      float64 `json:"monthly_price"`
	EndOfService      bool    `json:"end_of_service"`
	VolumesConstraint struct {
		MinSize int64 `json:"min_size"`
	} `json:"volumes_constraint"`
}

func (s *scaleway) Sizes(ctx context.Context, place string) ([]Size, error) {
	zone := cmp.Or(place, "fr-par-1")
	seen := map[string]bool{}
	var list []pricedSize
	for page := 1; page <= maxPages; page++ {
		var resp struct {
			Servers map[string]scalewayServerSpec `json:"servers"`
		}
		endpoint := fmt.Sprintf("/instance/v1/zones/%s/products/servers?per_page=100&page=%d", url.PathEscape(zone), page)
		if err := s.do(ctx, "GET", endpoint, nil, &resp); err != nil {
			return nil, err
		}
		list = appendScalewaySizes(list, seen, resp.Servers)
		if len(resp.Servers) < 100 {
			break
		}
	}
	return sortPricedSizes(list), nil
}

func appendScalewaySizes(list []pricedSize, seen map[string]bool, servers map[string]scalewayServerSpec) []pricedSize {
	for id, srv := range servers {
		if id == "" || seen[id] || srv.EndOfService || srv.NCPUs <= 0 || srv.MonthlyPrice <= 0 {
			continue
		}
		seen[id] = true
		ramMB := int(srv.RAM / (1024 * 1024))
		diskGB := int(srv.VolumesConstraint.MinSize / 1_000_000_000)
		list = append(list, pricedSize{
			size: Size{
				ID:    id,
				Label: formatSpec(srv.NCPUs, ramMB, diskGB),
				Price: fmt.Sprintf("€%.2f/mo", srv.MonthlyPrice),
			},
			price: srv.MonthlyPrice,
		})
	}
	return list
}

func (s *scaleway) hasKey(ctx context.Context, projectID, pub string) (bool, error) {
	seen := 0
	for page := 1; page <= maxPages; page++ {
		var list struct {
			SSHKeys []struct {
				ID        string `json:"id"`
				PublicKey string `json:"public_key"`
			} `json:"ssh_keys"`
			TotalCount int `json:"total_count"`
		}
		path := fmt.Sprintf("/iam/v1alpha1/ssh-keys?project_id=%s&page=%d&page_size=100", url.QueryEscape(projectID), page)
		if err := s.do(ctx, "GET", path, nil, &list); err != nil {
			return false, err
		}
		for _, k := range list.SSHKeys {
			if sameKey(k.PublicKey, pub) {
				return true, nil
			}
		}
		seen += len(list.SSHKeys)
		if len(list.SSHKeys) == 0 || seen >= list.TotalCount {
			return false, nil
		}
	}
	return false, nil
}

func (s *scaleway) ensureKey(ctx context.Context, projectID, pub string) error {
	found, err := s.hasKey(ctx, projectID, pub)
	if err != nil || found {
		return err
	}
	in := map[string]string{
		"name":       keyLabel(pub),
		"public_key": strings.TrimSpace(pub),
		"project_id": projectID,
	}
	return s.do(ctx, "POST", "/iam/v1alpha1/ssh-keys", in, nil)
}

type scalewayServer struct {
	ID       string `json:"id"`
	PublicIP struct {
		Address string `json:"address"`
	} `json:"public_ip"`
}

func (s *scaleway) Create(ctx context.Context, spec Spec) (Created, error) {
	projectID, err := s.project(ctx)
	if err != nil {
		return Created{}, err
	}
	if err := s.ensureKey(ctx, projectID, spec.SSHKey); err != nil {
		return Created{}, err
	}
	zone := url.PathEscape(spec.Place)
	in := map[string]any{
		"name":                spec.Name,
		"commercial_type":     spec.Size,
		"image":               "ubuntu_noble",
		"project":             projectID,
		"dynamic_ip_required": true,
	}
	var resp struct {
		Server scalewayServer `json:"server"`
	}
	if err := s.do(ctx, "POST", "/instance/v1/zones/"+zone+"/servers", in, &resp); err != nil {
		return Created{}, err
	}
	id := strings.TrimSpace(resp.Server.ID)
	if id == "" {
		return Created{}, errors.New("Scaleway did not return a server ID")
	}
	escapedID := url.PathEscape(id)
	if err := s.do(ctx, "POST", "/instance/v1/zones/"+zone+"/servers/"+escapedID+"/action", map[string]string{"action": "poweron"}, nil); err != nil {
		return Created{ID: id}, err
	}
	ip, err := waitIP(ctx, resp.Server.PublicIP.Address, func(ctx context.Context) (string, error) {
		var got struct {
			Server scalewayServer `json:"server"`
		}
		if err := s.do(ctx, "GET", "/instance/v1/zones/"+zone+"/servers/"+escapedID, nil, &got); err != nil {
			return "", err
		}
		return got.Server.PublicIP.Address, nil
	})
	if err != nil {
		return Created{ID: id}, err
	}
	ip, err = checkServerIP("Scaleway", ip)
	if err != nil {
		return Created{ID: id}, err
	}
	return Created{ID: id, IP: ip}, nil
}
