package provider

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const hetznerBaseURL = "https://api.hetzner.cloud/v1"

type hetzner struct {
	token   string
	baseURL string
}

func (h *hetzner) Places(ctx context.Context) ([]Place, error) {
	var resp struct {
		Locations []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			City        string `json:"city"`
			Country     string `json:"country"`
		} `json:"locations"`
	}
	if err := doBearer(ctx, "GET", h.baseURL+"/locations", h.token, nil, &resp); err != nil {
		return nil, err
	}
	places := make([]Place, 0, len(resp.Locations))
	for _, loc := range resp.Locations {
		if loc.Name == "" {
			continue
		}
		label := loc.Description
		if loc.City != "" && loc.Country != "" {
			label = loc.City + ", " + loc.Country
		}
		places = append(places, Place{ID: loc.Name, Name: label})
	}
	return places, nil
}

type hetznerPrice struct {
	Location     string `json:"location"`
	PriceMonthly struct {
		Gross string `json:"gross"`
	} `json:"price_monthly"`
}

func hetznerMonthlyPrice(prices []hetznerPrice, place string) string {
	for _, p := range prices {
		if place == "" || p.Location == place {
			return p.PriceMonthly.Gross
		}
	}
	return ""
}

func (h *hetzner) Sizes(ctx context.Context, place string) ([]Size, error) {
	var resp struct {
		ServerTypes []struct {
			Name         string         `json:"name"`
			Cores        int            `json:"cores"`
			Memory       float64        `json:"memory"`
			Disk         int            `json:"disk"`
			Architecture string         `json:"architecture"`
			Deprecated   bool           `json:"deprecated"`
			Prices       []hetznerPrice `json:"prices"`
		} `json:"server_types"`
	}
	if err := doBearer(ctx, "GET", h.baseURL+"/server_types?per_page=50", h.token, nil, &resp); err != nil {
		return nil, err
	}
	var list []pricedSize
	for _, st := range resp.ServerTypes {
		if st.Deprecated || st.Name == "" || st.Cores <= 0 {
			continue
		}
		monthly := hetznerMonthlyPrice(st.Prices, place)
		if monthly == "" {
			continue
		}
		amount, err := strconv.ParseFloat(monthly, 64)
		if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 {
			continue
		}
		label := fmt.Sprintf("%d vCPU, %g GB RAM, %d GB disk", st.Cores, st.Memory, st.Disk)
		if st.Architecture != "" {
			label += " (" + st.Architecture + ")"
		}
		list = append(list, pricedSize{
			size:  Size{ID: st.Name, Label: label, Price: fmt.Sprintf("€%.2f/mo", amount)},
			price: amount,
		})
	}
	return sortPricedSizes(list), nil
}

func (h *hetzner) findKey(ctx context.Context, pub string) (int64, error) {
	for page := 1; page <= maxPages; page++ {
		var list struct {
			SSHKeys []struct {
				ID        int64  `json:"id"`
				PublicKey string `json:"public_key"`
			} `json:"ssh_keys"`
			Meta struct {
				Pagination struct {
					NextPage *int `json:"next_page"`
				} `json:"pagination"`
			} `json:"meta"`
		}
		path := fmt.Sprintf("/ssh_keys?per_page=50&page=%d", page)
		if err := doBearer(ctx, "GET", h.baseURL+path, h.token, nil, &list); err != nil {
			return 0, err
		}
		for _, k := range list.SSHKeys {
			if k.ID > 0 && sameKey(k.PublicKey, pub) {
				return k.ID, nil
			}
		}
		if list.Meta.Pagination.NextPage == nil || *list.Meta.Pagination.NextPage <= page {
			return 0, nil
		}
	}
	return 0, nil
}

func (h *hetzner) ensureKey(ctx context.Context, pub string) (int64, error) {
	id, err := h.findKey(ctx, pub)
	if err != nil || id > 0 {
		return id, err
	}
	var created struct {
		SSHKey struct {
			ID int64 `json:"id"`
		} `json:"ssh_key"`
	}
	in := map[string]string{"name": keyLabel(pub), "public_key": strings.TrimSpace(pub)}
	if err := doBearer(ctx, "POST", h.baseURL+"/ssh_keys", h.token, in, &created); err != nil {
		return 0, err
	}
	if created.SSHKey.ID <= 0 {
		return 0, errors.New("Hetzner did not return an SSH key ID")
	}
	return created.SSHKey.ID, nil
}

type hetznerServer struct {
	ID        int64 `json:"id"`
	PublicNet struct {
		IPv4 struct {
			IP string `json:"ip"`
		} `json:"ipv4"`
	} `json:"public_net"`
}

func (h *hetzner) Create(ctx context.Context, spec Spec) (Created, error) {
	keyID, err := h.ensureKey(ctx, spec.SSHKey)
	if err != nil {
		return Created{}, err
	}
	in := map[string]any{
		"name":               spec.Name,
		"server_type":        spec.Size,
		"location":           spec.Place,
		"image":              "ubuntu-24.04",
		"ssh_keys":           []int64{keyID},
		"start_after_create": true,
	}
	var resp struct {
		Server hetznerServer `json:"server"`
	}
	if err := doBearer(ctx, "POST", h.baseURL+"/servers", h.token, in, &resp); err != nil {
		return Created{}, err
	}
	if resp.Server.ID <= 0 {
		return Created{}, errors.New("Hetzner did not return a server ID")
	}
	id := strconv.FormatInt(resp.Server.ID, 10)
	ip, err := waitIP(ctx, resp.Server.PublicNet.IPv4.IP, func(ctx context.Context) (string, error) {
		var got struct {
			Server hetznerServer `json:"server"`
		}
		if err := doBearer(ctx, "GET", h.baseURL+"/servers/"+id, h.token, nil, &got); err != nil {
			return "", err
		}
		return got.Server.PublicNet.IPv4.IP, nil
	})
	if err != nil {
		return Created{ID: id}, err
	}
	ip, err = checkServerIP("Hetzner", ip)
	if err != nil {
		return Created{ID: id}, err
	}
	return Created{ID: id, IP: ip}, nil
}
