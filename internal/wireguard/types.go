package wireguard

type ClientResponse struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Enabled bool   `json:"enabled"`
	Config  string `json:"config,omitempty"`
}

type Status struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Interface string `json:"interface"`
	Clients   int    `json:"clients"`
}

type StatusError struct {
	Code    int
	Message string
}

func (e *StatusError) Error() string {
	return e.Message
}
