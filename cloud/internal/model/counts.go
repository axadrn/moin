package model

type Period struct {
	Month int64 `json:"month"`
	Year  int64 `json:"year"`
	Total int64 `json:"total"`
}

type Totals struct {
	Deploys Period `json:"deploys"`
	Servers int64  `json:"servers"`
	Apps    int64  `json:"apps"`
}
