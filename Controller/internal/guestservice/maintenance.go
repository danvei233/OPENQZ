package guestservice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	hostv1 "openqz/controller/sdk/host/v1"
	guestv1 "openqz/guest-protocol/v1"
)

func (o *Operations) RestartAgent(ctx context.Context, scope hostv1.GuestScope) error {
	req := &guestv1.Request{Operation: &guestv1.Request_Agent{Agent: &guestv1.AgentRequest{
		Operation: &guestv1.AgentRequest_Restart{Restart: &guestv1.Empty{}},
	}}}
	res, err := o.call(ctx, scope, OperationRestart, nil, req)
	if err == nil && res.GetOk() == nil {
		return errors.New("missing guest restart acknowledgement")
	}
	return err
}

func (o *Operations) UpdateAgent(ctx context.Context, scope hostv1.GuestScope, release hostv1.GuestRelease) (hostv1.GuestReleaseStatus, error) {
	digest := sha256.Sum256(release.Manifest)
	status := hostv1.GuestReleaseStatus{ID: hex.EncodeToString(digest[:])}
	req := &guestv1.Request{Operation: &guestv1.Request_Agent{Agent: &guestv1.AgentRequest{
		Operation: &guestv1.AgentRequest_Update{Update: &guestv1.Update{
			ReleaseManifest: release.Manifest, ManifestSignature: release.Signature, StagedArtifactId: release.Artifact,
		}},
	}}}
	res, err := o.call(ctx, scope, OperationUpdate, nil, req)
	if err != nil || res.GetOk() == nil {
		if err == nil {
			err = errors.New("missing guest update acknowledgement")
		}
		return status, err
	}
	status.Outcome = "scheduled"
	return status, nil
}

func (o *Operations) GetUpdateStatus(ctx context.Context, scope hostv1.GuestScope, id string) (hostv1.GuestReleaseStatus, error) {
	digest, err := hex.DecodeString(id)
	if err != nil || len(digest) != sha256.Size {
		return hostv1.GuestReleaseStatus{}, errors.New("invalid release manifest digest")
	}
	id = hex.EncodeToString(digest)
	req := &guestv1.Request{Operation: &guestv1.Request_Agent{Agent: &guestv1.AgentRequest{
		Operation: &guestv1.AgentRequest_UpdateStatus{UpdateStatus: id},
	}}}
	res, err := o.call(ctx, scope, OperationUpdateStatus, nil, req)
	if err != nil {
		return hostv1.GuestReleaseStatus{}, err
	}
	s := res.GetUpdateStatus()
	if s.GetId() != id || s.GetOutcome() == "" {
		return hostv1.GuestReleaseStatus{}, errors.New("missing guest update status")
	}
	return hostv1.GuestReleaseStatus{ID: id, Version: s.GetVersion(), Outcome: s.GetOutcome(), Error: s.GetError()}, nil
}

var _ hostv1.GuestMaintenance = (*Operations)(nil)
