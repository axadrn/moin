package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const digitaloceanBaseURL = "https://api.digitalocean.com/v2"

type digitalocean struct {
	token   string
	baseURL string
}

func (d *digitalocean) Places(ctx context.Context) ([]Place, error) {
	var resp struct {
		Regions []struct {
			Slug      string `json:"slug"`
			Name      string `json:"name"`
			Available bool   `json:"available"`
		} `json:"regions"`
	}
	if err := doBearer(ctx, "GET", d.baseURL+"/regions?per_page=200", d.token, nil, &resp); err != nil {
		return nil, err
	}
	places := make([]Place, 0, len(resp.Regions))
	for _, r := range resp.Regions {
		if !r.Available || r.Slug == "" {
			continue
		}
		places = append(places, Place{ID: r.Slug, Name: r.Name})
	}
	return places, nil
}

func (d *digitalocean) Sizes(ctx context.Context, place string) ([]Size, error) {
	var resp struct {
		Sizes []struct {
			Slug         string   `json:"slug"`
			Memory       int      `json:"memory"`
			VCPUs        int      `json:"vcpus"`
			Disk         int      `json:"disk"`
			PriceMonthly float64  `json:"price_monthly"`
			Regions      []string `json:"regions"`
			Available    bool     `json:"available"`
		} `json:"sizes"`
	}
	if err := doBearer(ctx, "GET", d.baseURL+"/sizes?per_page=200", d.token, nil, &resp); err != nil {
		return nil, err
	}
	var list []pricedSize
	for _, s := range resp.Sizes {
		if !s.Available || s.Slug == "" {
			continue
		}
		if place != "" && !slices.Contains(s.Regions, place) {
			continue
		}
		list = append(list, pricedSize{
			size: Size{
				ID:    s.Slug,
				Label: formatSpec(s.VCPUs, s.Memory, s.Disk),
				Price: fmt.Sprintf("$%g/mo", s.PriceMonthly),
			},
			price: s.PriceMonthly,
		})
	}
	return sortPricedSizes(list), nil
}

func (d *digitalocean) ensureKey(ctx context.Context, pub string) (int64, error) {
	var list struct {
		SSHKeys []struct {
			ID        int64  `json:"id"`
			PublicKey string `json:"public_key"`
		} `json:"ssh_keys"`
	}
	if err := doBearer(ctx, "GET", d.baseURL+"/account/keys?per_page=200", d.token, nil, &list); err != nil {
		return 0, err
	}
	for _, k := range list.SSHKeys {
		if k.ID > 0 && sameKey(k.PublicKey, pub) {
			return k.ID, nil
		}
	}
	var created struct {
		SSHKey struct {
			ID int64 `json:"id"`
		} `json:"ssh_key"`
	}
	in := map[string]string{"name": keyLabel(pub), "public_key": strings.TrimSpace(pub)}
	if err := doBearer(ctx, "POST", d.baseURL+"/account/keys", d.token, in, &created); err != nil {
		return 0, err
	}
	if created.SSHKey.ID <= 0 {
		return 0, errors.New("DigitalOcean did not return an SSH key ID")
	}
	return created.SSHKey.ID, nil
}

type doDroplet struct {
	ID       int64 `json:"id"`
	Networks struct {
		V4 []struct {
			IPAddress string `json:"ip_address"`
			Type      string `json:"type"`
		} `json:"v4"`
	} `json:"networks"`
}

func (dr doDroplet) publicIP() string {
	for _, net := range dr.Networks.V4 {
		if net.Type == "public" && net.IPAddress != "" {
			return net.IPAddress
		}
	}
	return ""
}

func (d *digitalocean) Create(ctx context.Context, spec Spec) (Created, error) {
	keyID, err := d.ensureKey(ctx, spec.SSHKey)
	if err != nil {
		return Created{}, err
	}
	in := map[string]any{
		"name":     spec.Name,
		"region":   spec.Place,
		"size":     spec.Size,
		"image":    "ubuntu-24-04-x64",
		"ssh_keys": []int64{keyID},
	}
	var resp struct {
		Droplet doDroplet `json:"droplet"`
	}
	if err := doBearer(ctx, "POST", d.baseURL+"/droplets", d.token, in, &resp); err != nil {
		return Created{}, err
	}
	if resp.Droplet.ID <= 0 {
		return Created{}, errors.New("DigitalOcean did not return a server ID")
	}
	id := strconv.FormatInt(resp.Droplet.ID, 10)
	ip, err := waitIP(ctx, resp.Droplet.publicIP(), func(ctx context.Context) (string, error) {
		var got struct {
			Droplet doDroplet `json:"droplet"`
		}
		if err := doBearer(ctx, "GET", d.baseURL+"/droplets/"+id, d.token, nil, &got); err != nil {
			return "", err
		}
		return got.Droplet.publicIP(), nil
	})
	if err != nil {
		return Created{ID: id}, err
	}
	ip, err = checkServerIP("DigitalOcean", ip)
	if err != nil {
		return Created{ID: id}, err
	}
	return Created{ID: id, IP: ip}, nil
}
