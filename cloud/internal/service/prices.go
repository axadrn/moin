package service

import (
	"encoding/json"
	"io/fs"

	"github.com/axadrn/moin/cloud/internal/model"
)

func Prices(files fs.FS) ([]model.Price, error) {
	data, err := fs.ReadFile(files, "prices.json")
	if err != nil {
		return nil, err
	}
	var prices []model.Price
	return prices, json.Unmarshal(data, &prices)
}
