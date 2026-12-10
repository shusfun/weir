package contracts

type EdgePoolEntry struct {
	ID      string `json:"id"`
	Addr    string `json:"addr"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}
