package provider

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

const (
	vultrBaseURL  = "https://api.vultr.com/v2"
	vultrUbuntu24 = 2284
)

type vultr struct {
	token   string
	baseURL string
}

func (v *vultr) do(ctx context.Context, method, path string, in, out any) error {
	err := doBearer(ctx, method, v.baseURL+path, v.token, in, out)
	var ae *apiError
	if errors.As(err, &ae) && (ae.status == http.StatusUnauthorized || ae.status == http.StatusForbidden) {
		return fmt.Errorf("%w (check VULTR_API_KEY and allow your IP under Vultr Account -> API -> Access Control)", ae)
	}
	return err
}

func (v *vultr) Places(ctx context.Context) ([]Place, error) {
	var resp struct {
		Regions []struct {
			ID      string `json:"id"`
			City    string `json:"city"`
			Country string `json:"country"`
		} `json:"regions"`
	}
	if err := v.do(ctx, "GET", "/regions?per_page=500", nil, &resp); err != nil {
		return nil, err
	}
	places := make([]Place, 0, len(resp.Regions))
	for _, r := range resp.Regions {
		if r.ID == "" {
			continue
		}
		name := cmp.Or(r.City, r.ID)
		if r.City != "" && r.Country != "" {
			name = r.City + ", " + r.Country
		}
		places = append(places, Place{ID: r.ID, Name: name})
	}
	return places, nil
}

func (v *vultr) Sizes(ctx context.Context, place string) ([]Size, error) {
	var resp struct {
		Plans []struct {
			ID          string   `json:"id"`
			VCPUCount   int      `json:"vcpu_count"`
			RAM         int      `json:"ram"`
			Disk        int      `json:"disk"`
			MonthlyCost float64  `json:"monthly_cost"`
			Locations   []string `json:"locations"`
		} `json:"plans"`
	}
	if err := v.do(ctx, "GET", "/plans?per_page=500", nil, &resp); err != nil {
		return nil, err
	}
	var list []pricedSize
	for _, p := range resp.Plans {
		if p.ID == "" || p.VCPUCount <= 0 || p.RAM <= 0 {
			continue
		}
		if place != "" && !slices.Contains(p.Locations, place) {
			continue
		}
		list = append(list, pricedSize{
			size: Size{
				ID:    p.ID,
				Label: formatSpec(p.VCPUCount, p.RAM, p.Disk),
				Price: fmt.Sprintf("$%g/mo", p.MonthlyCost),
			},
			price: p.MonthlyCost,
		})
	}
	return sortPricedSizes(list), nil
}

func (v *vultr) ensureKey(ctx context.Context, pub string) (string, error) {
	var list struct {
		SSHKeys []struct {
			ID     string `json:"id"`
			SSHKey string `json:"ssh_key"`
		} `json:"ssh_keys"`
	}
	if err := v.do(ctx, "GET", "/ssh-keys?per_page=500", nil, &list); err != nil {
		return "", err
	}
	for _, k := range list.SSHKeys {
		if k.ID != "" && sameKey(k.SSHKey, pub) {
			return k.ID, nil
		}
	}
	var created struct {
		SSHKey struct {
			ID string `json:"id"`
		} `json:"ssh_key"`
	}
	in := map[string]string{"name": keyLabel(pub), "ssh_key": strings.TrimSpace(pub)}
	if err := v.do(ctx, "POST", "/ssh-keys", in, &created); err != nil {
		return "", err
	}
	if created.SSHKey.ID == "" {
		return "", errors.New("Vultr did not return an SSH key ID")
	}
	return created.SSHKey.ID, nil
}

type vultrInstance struct {
	ID     string `json:"id"`
	MainIP string `json:"main_ip"`
}

func (v *vultr) Create(ctx context.Context, spec Spec) (Created, error) {
	keyID, err := v.ensureKey(ctx, spec.SSHKey)
	if err != nil {
		return Created{}, err
	}
	in := map[string]any{
		"region":    spec.Place,
		"plan":      spec.Size,
		"os_id":     vultrUbuntu24,
		"label":     spec.Name,
		"hostname":  spec.Name,
		"sshkey_id": []string{keyID},
	}
	var resp struct {
		Instance vultrInstance `json:"instance"`
	}
	if err := v.do(ctx, "POST", "/instances", in, &resp); err != nil {
		return Created{}, err
	}
	id := strings.TrimSpace(resp.Instance.ID)
	if id == "" {
		return Created{}, errors.New("Vultr did not return a server ID")
	}
	ip, err := waitIP(ctx, resp.Instance.MainIP, func(ctx context.Context) (string, error) {
		var got struct {
			Instance vultrInstance `json:"instance"`
		}
		if err := v.do(ctx, "GET", "/instances/"+url.PathEscape(id), nil, &got); err != nil {
			return "", err
		}
		return got.Instance.MainIP, nil
	})
	if err != nil {
		return Created{ID: id}, err
	}
	ip, err = checkServerIP("Vultr", ip)
	if err != nil {
		return Created{ID: id}, err
	}
	return Created{ID: id, IP: ip}, nil
}
