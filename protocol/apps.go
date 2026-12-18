package protocol

type LogsRequest struct {
	App  string `json:"app"`
	Tail int    `json:"tail"`
}

type LogsResult struct {
	Lines []string `json:"lines"`
}
