package service

import (
	"encoding/json"
	"fmt"
	"io/fs"

	"github.com/axadrn/moin/cloud/internal/model"
)

func LoadTweets(files fs.FS) ([]model.Tweet, error) {
	data, err := fs.ReadFile(files, "tweets.json")
	if err != nil {
		return nil, err
	}
	var all []model.Tweet
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("tweets.json: %w", err)
	}
	return all, nil
}
