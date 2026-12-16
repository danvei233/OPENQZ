package hostv1

import "context"

type NetworkRole string

const (
	PublicNetwork NetworkRole = "public"
	NATNetwork    NetworkRole = "nat"
	VPCNetwork    NetworkRole = "vpc"
)

// A NAT attachment holds the guest address for outbound routing. Its public
// ingress association is separate. VPC addresses are scoped to a VPC.
type Attachment struct {
	ID            ID          `json:"id"`
	PoolID        ID          `json:"poolId"`
	Role          NetworkRole `json:"role"`
	AddressCIDR   string      `json:"addressCidr"`
	Gateway       string      `json:"gateway,omitempty"`
	DNS           []string    `json:"dns,omitempty"`
	MAC           string      `json:"mac,omitempty"`
	VPCID         ID          `json:"vpcId,omitempty"`
	PublicEntryID ID          `json:"publicEntryId,omitempty"`
}

type NetworkPlan struct {
	Attachments    []Attachment `json:"attachments"`
	EgressBitsSec  *uint64      `json:"egressBitsSec,omitempty"`
	IngressBitsSec *uint64      `json:"ingressBitsSec,omitempty"`
	PolicyID       ID           `json:"policyId,omitempty"`
}

type NetworkState struct {
	Plan     NetworkPlan `json:"plan"`
	Enabled  bool        `json:"enabled"`
	Revision int64       `json:"revision"`
}

type ApplyNetworkRequest struct {
	Mutation
	Plan NetworkPlan `json:"plan"`
}

type NetworkEnabledRequest struct {
	Mutation
	Enabled bool `json:"enabled"`
}

type Network interface {
	GetNetwork(context.Context, InstanceQuery) (NetworkState, error)
	ApplyNetwork(context.Context, ApplyNetworkRequest) (Receipt, error)
	SetNetworkEnabled(context.Context, NetworkEnabledRequest) (Receipt, error)
}

type Mapping struct {
	ID            ID     `json:"id"`
	PublicEntryID ID     `json:"publicEntryId"`
	Protocol      string `json:"protocol"` // tcp or udp; use two records for both.
	ExternalPort  uint16 `json:"externalPort"`
	AttachmentID  ID     `json:"attachmentId"`
	InternalPort  uint16 `json:"internalPort"`
	Managed       bool   `json:"managed"`
}

type ApplyMappingRequest struct {
	Mutation
	Mapping Mapping `json:"mapping"`
}

type ResourceMutation struct {
	Mutation
	ResourceID ID `json:"resourceId"`
}

type PortMapping interface {
	ListMappings(context.Context, InstancePage) (ResultPage[Mapping], error)
	ApplyMapping(context.Context, ApplyMappingRequest) (Receipt, error)
	DeleteMapping(context.Context, ResourceMutation) (Receipt, error)
}

type Site struct {
	ID           ID     `json:"id"`
	Domain       string `json:"domain"`
	AttachmentID ID     `json:"attachmentId"`
	TargetPort   uint16 `json:"targetPort"`
	TLSProfileID ID     `json:"tlsProfileId,omitempty"`
}

type ApplySiteRequest struct {
	Mutation
	Site Site `json:"site"`
}

type WebSite interface {
	ListSites(context.Context, InstancePage) (ResultPage[Site], error)
	ApplySite(context.Context, ApplySiteRequest) (Receipt, error)
	DeleteSite(context.Context, ResourceMutation) (Receipt, error)
}
