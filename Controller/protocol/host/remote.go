package hostwire

// RemoteRequest is only carried by the authenticated, non-public console channel.
// The browser never supplies an address, VM ID, port, or controller identity.
type RemoteRequest struct {
	Operation   string `json:"operation"`
	Ticket      string `json:"ticket,omitempty"`
	Reverse     string `json:"reverse,omitempty"`
	Instance    int64  `json:"instance,omitempty"`
	Name        string `json:"name,omitempty"`
	VM          string `json:"vm,omitempty"`
	Protocol    string `json:"protocol,omitempty"`
	Domain      string `json:"domain,omitempty"`
	Port        int    `json:"port,omitempty"`
	Certificate string `json:"certificate,omitempty"`
}

type RemoteReply struct {
	Direct string `json:"direct,omitempty"`
	CSR    string `json:"csr,omitempty"`
}

const RemoteReverse = "/api/v1/controller/remote"
