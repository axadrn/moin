package provider

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
)

const upcloudBaseURL = "https://api.upcloud.com/1.3"

type upcloud struct {
	token     string
	baseURL   string
	planDisks map[string]int
}

type upcloudPlan struct {
	Name         string `json:"name"`
	CoreNumber   int    `json:"core_number"`
	MemoryAmount int    `json:"memory_amount"`
	StorageSize  int    `json:"storage_size"`
}

func (u *upcloud) Places(ctx context.Context) ([]Place, error) {
	var resp struct {
		Zones struct {
			Zone []struct {
				ID          string `json:"id"`
				Description string `json:"description"`
				Public      string `json:"public"`
			} `json:"zone"`
		} `json:"zones"`
	}
	if err := doBearer(ctx, "GET", u.baseURL+"/zone", u.token, nil, &resp); err != nil {
		return nil, err
	}
	places := make([]Place, 0, len(resp.Zones.Zone))
	for _, z := range resp.Zones.Zone {
		if z.ID == "" || (z.Public != "" && z.Public != "yes") {
			continue
		}
		places = append(places, Place{ID: z.ID, Name: z.Description})
	}
	return places, nil
}

func (u *upcloud) fetchPlans(ctx context.Context) ([]upcloudPlan, error) {
	var resp struct {
		Plans struct {
			Plan []upcloudPlan `json:"plan"`
		} `json:"plans"`
	}
	if err := doBearer(ctx, "GET", u.baseURL+"/plan", u.token, nil, &resp); err != nil {
		return nil, err
	}
	disks := make(map[string]int, len(resp.Plans.Plan))
	for _, p := range resp.Plans.Plan {
		if p.Name != "" && p.StorageSize > 0 {
			disks[p.Name] = p.StorageSize
		}
	}
	u.planDisks = disks
	return resp.Plans.Plan, nil
}

func (u *upcloud) planStorageSize(ctx context.Context, plan string) (int, error) {
	if u.planDisks == nil {
		if _, err := u.fetchPlans(ctx); err != nil {
			return 0, err
		}
	}
	return u.planDisks[plan], nil
}

func (u *upcloud) Sizes(ctx context.Context, place string) ([]Size, error) {
	plans, err := u.fetchPlans(ctx)
	if err != nil {
		return nil, err
	}
	type ranked struct {
		size Size
		cpu  int
		ram  int
		disk int
	}
	list := make([]ranked, 0, len(plans))
	for _, p := range plans {
		if p.Name == "" || p.CoreNumber <= 0 || p.MemoryAmount <= 0 {
			continue
		}
		list = append(list, ranked{
			size: Size{ID: p.Name, Label: formatSpec(p.CoreNumber, p.MemoryAmount, p.StorageSize)},
			cpu:  p.CoreNumber,
			ram:  p.MemoryAmount,
			disk: p.StorageSize,
		})
	}
	slices.SortFunc(list, func(a, b ranked) int {
		return cmp.Or(
			cmp.Compare(a.cpu, b.cpu),
			cmp.Compare(a.ram, b.ram),
			cmp.Compare(a.disk, b.disk),
			cmp.Compare(a.size.ID, b.size.ID),
		)
	})
	sizes := make([]Size, len(list))
	for i, item := range list {
		sizes[i] = item.size
	}
	return sizes, nil
}

func (u *upcloud) ubuntuTemplate(ctx context.Context) (string, error) {
	var resp struct {
		Storages struct {
			Storage []struct {
				UUID  string `json:"uuid"`
				Title string `json:"title"`
			} `json:"storage"`
		} `json:"storages"`
	}
	if err := doBearer(ctx, "GET", u.baseURL+"/storage/template", u.token, nil, &resp); err != nil {
		return "", err
	}
	for _, s := range resp.Storages.Storage {
		title := strings.ToLower(s.Title)
		if s.UUID != "" && strings.Contains(title, "ubuntu") && strings.Contains(title, "24.04") {
			return s.UUID, nil
		}
	}
	return "", errors.New("UpCloud has no Ubuntu 24.04 image available")
}

type upcloudServer struct {
	UUID        string `json:"uuid"`
	IPAddresses struct {
		IPAddress []struct {
			Access  string `json:"access"`
			Address string `json:"address"`
			Family  string `json:"family"`
		} `json:"ip_address"`
	} `json:"ip_addresses"`
}

func (s upcloudServer) publicIP() string {
	for _, addr := range s.IPAddresses.IPAddress {
		if addr.Access == "public" && addr.Family == "IPv4" && addr.Address != "" {
			return addr.Address
		}
	}
	return ""
}

func upcloudCreateBody(spec Spec, template string, storageSize int) map[string]any {
	disk := map[string]any{
		"action":  "clone",
		"storage": template,
		"title":   spec.Name,
		"tier":    "maxiops",
	}
	if storageSize > 0 {
		disk["size"] = storageSize
	}
	login := map[string]any{
		"username": "root",
		"ssh_keys": map[string]any{"ssh_key": []string{strings.TrimSpace(spec.SSHKey)}},
	}
	return map[string]any{
		"server": map[string]any{
			"zone":            spec.Place,
			"title":           spec.Name,
			"hostname":        spec.Name,
			"plan":            spec.Size,
			"metadata":        "yes",
			"storage_devices": map[string]any{"storage_device": []map[string]any{disk}},
			"login_user":      login,
		},
	}
}

func (u *upcloud) Create(ctx context.Context, spec Spec) (Created, error) {
	template, err := u.ubuntuTemplate(ctx)
	if err != nil {
		return Created{}, err
	}
	storageSize, err := u.planStorageSize(ctx, spec.Size)
	if err != nil {
		return Created{}, err
	}
	var resp struct {
		Server upcloudServer `json:"server"`
	}
	if err := doBearer(ctx, "POST", u.baseURL+"/server", u.token, upcloudCreateBody(spec, template, storageSize), &resp); err != nil {
		return Created{}, err
	}
	id := strings.TrimSpace(resp.Server.UUID)
	if id == "" {
		return Created{}, errors.New("UpCloud did not return a server ID")
	}
	ip, err := waitIP(ctx, resp.Server.publicIP(), func(ctx context.Context) (string, error) {
		var got struct {
			Server upcloudServer `json:"server"`
		}
		if err := doBearer(ctx, "GET", u.baseURL+"/server/"+url.PathEscape(id), u.token, nil, &got); err != nil {
			return "", err
		}
		return got.Server.publicIP(), nil
	})
	if err != nil {
		return Created{ID: id}, err
	}
	ip, err = checkServerIP("UpCloud", ip)
	if err != nil {
		return Created{ID: id}, err
	}
	return Created{ID: id, IP: ip}, nil
}
