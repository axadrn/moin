package provider

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/axadrn/moin/internal/netutil"
)

const linodeBaseURL = "https://api.linode.com/v4"

type linode struct {
	token   string
	baseURL string
}

func (l *linode) Places(ctx context.Context) ([]Place, error) {
	var resp struct {
		Data []struct {
			ID     string `json:"id"`
			Label  string `json:"label"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := doBearer(ctx, "GET", l.baseURL+"/regions?page_size=500", l.token, nil, &resp); err != nil {
		return nil, err
	}
	places := make([]Place, 0, len(resp.Data))
	for _, r := range resp.Data {
		if r.ID == "" || (r.Status != "" && r.Status != "ok") {
			continue
		}
		places = append(places, Place{ID: r.ID, Name: r.Label})
	}
	return places, nil
}

type linodeRegionPrice struct {
	ID      string   `json:"id"`
	Monthly *float64 `json:"monthly"`
}

func linodeMonthlyPrice(base float64, regions []linodeRegionPrice, place string) float64 {
	if place == "" {
		return base
	}
	for _, rp := range regions {
		if rp.ID == place && rp.Monthly != nil && *rp.Monthly >= 0 {
			return *rp.Monthly
		}
	}
	return base
}

func (l *linode) Sizes(ctx context.Context, place string) ([]Size, error) {
	var resp struct {
		Data []struct {
			ID     string `json:"id"`
			VCPUs  int    `json:"vcpus"`
			Memory int    `json:"memory"`
			Disk   int    `json:"disk"`
			Price  struct {
				Monthly float64 `json:"monthly"`
			} `json:"price"`
			RegionPrices []linodeRegionPrice `json:"region_prices"`
		} `json:"data"`
	}
	if err := doBearer(ctx, "GET", l.baseURL+"/linode/types?page_size=500", l.token, nil, &resp); err != nil {
		return nil, err
	}
	var list []pricedSize
	for _, t := range resp.Data {
		if t.ID == "" || t.VCPUs <= 0 || t.Memory <= 0 {
			continue
		}
		monthly := linodeMonthlyPrice(t.Price.Monthly, t.RegionPrices, place)
		list = append(list, pricedSize{
			size: Size{
				ID:    t.ID,
				Label: formatSpec(t.VCPUs, t.Memory, t.Disk/1024),
				Price: fmt.Sprintf("$%g/mo", monthly),
			},
			price: monthly,
		})
	}
	return sortPricedSizes(list), nil
}

func (l *linode) ensureKey(ctx context.Context, pub string) error {
	var list struct {
		Data []struct {
			ID     int64  `json:"id"`
			SSHKey string `json:"ssh_key"`
		} `json:"data"`
	}
	if err := doBearer(ctx, "GET", l.baseURL+"/profile/sshkeys?page_size=500", l.token, nil, &list); err != nil {
		return err
	}
	for _, k := range list.Data {
		if sameKey(k.SSHKey, pub) {
			return nil
		}
	}
	in := map[string]string{"label": keyLabel(pub), "ssh_key": strings.TrimSpace(pub)}
	return doBearer(ctx, "POST", l.baseURL+"/profile/sshkeys", l.token, in, nil)
}

func linodePublicIP(ips []string) string {
	fallback := ""
	for _, raw := range ips {
		ip := strings.TrimSpace(raw)
		if ip == "" {
			continue
		}
		if _, ok := netutil.ParsePublicIP(ip); ok {
			return ip
		}
		if fallback == "" {
			fallback = ip
		}
	}
	return fallback
}

func (l *linode) Create(ctx context.Context, spec Spec) (Created, error) {
	if err := l.ensureKey(ctx, spec.SSHKey); err != nil {
		return Created{}, err
	}
	in := map[string]any{
		"region":          spec.Place,
		"type":            spec.Size,
		"image":           "linode/ubuntu24.04",
		"label":           spec.Name,
		"root_pass":       rand.Text() + "Aa1!",
		"authorized_keys": []string{strings.TrimSpace(spec.SSHKey)},
	}
	var resp struct {
		ID   int64    `json:"id"`
		IPv4 []string `json:"ipv4"`
	}
	if err := doBearer(ctx, "POST", l.baseURL+"/linode/instances", l.token, in, &resp); err != nil {
		return Created{}, err
	}
	if resp.ID <= 0 {
		return Created{}, errors.New("Linode did not return a server ID")
	}
	id := strconv.FormatInt(resp.ID, 10)
	ip, err := waitIP(ctx, linodePublicIP(resp.IPv4), func(ctx context.Context) (string, error) {
		var got struct {
			IPv4 []string `json:"ipv4"`
		}
		if err := doBearer(ctx, "GET", l.baseURL+"/linode/instances/"+id, l.token, nil, &got); err != nil {
			return "", err
		}
		return linodePublicIP(got.IPv4), nil
	})
	if err != nil {
		return Created{ID: id}, err
	}
	ip, err = checkServerIP("Linode", ip)
	if err != nil {
		return Created{ID: id}, err
	}
	return Created{ID: id, IP: ip}, nil
}
