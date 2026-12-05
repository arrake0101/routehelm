package app

import (
	"context"
	"strings"

	"routehelm/internal/subscription"
)

// SubscriptionService exposes the Wave 20 Nodes & Subscriptions (节点与订阅) module over Wails & HTTP RPC.
type SubscriptionService struct {
	deps *Deps
}

func NewSubscriptionService(deps *Deps) *SubscriptionService {
	return &SubscriptionService{deps: deps}
}

func (s *SubscriptionService) ListSources() ([]subscription.SubscriptionSource, error) {
	res, err := s.deps.Subscription.ListSources(context.Background())
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) SaveSource(in subscription.SaveSourceInput) (subscription.SubscriptionSource, error) {
	res, err := s.deps.Subscription.SaveSource(context.Background(), in)
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) DeleteSource(id string) error {
	return s.deps.scrubErr(s.deps.Subscription.DeleteSource(context.Background(), strings.TrimSpace(id)))
}

func (s *SubscriptionService) SyncSource(id string) (subscription.SyncSourceResult, error) {
	res, err := s.deps.Subscription.SyncSource(context.Background(), strings.TrimSpace(id))
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) ListNodes(filter subscription.SubscriptionNodeFilter) ([]subscription.ProxyNode, error) {
	res, err := s.deps.Subscription.ListNodes(context.Background(), filter)
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) SaveNode(in subscription.ProxyNode) (subscription.ProxyNode, error) {
	res, err := s.deps.Subscription.SaveNode(context.Background(), in)
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) UpdateNodeTier(id, tier string, confirmStrict bool) (subscription.ProxyNode, error) {
	res, err := s.deps.Subscription.UpdateNodeTier(context.Background(), strings.TrimSpace(id), tier, confirmStrict)
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) SetHostPrimaryNode(hostID, nodeID string) ([]subscription.ProxyNode, error) {
	res, err := s.deps.Subscription.SetHostPrimaryNode(context.Background(), strings.TrimSpace(hostID), strings.TrimSpace(nodeID))
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) DeleteNode(id string) error {
	return s.deps.scrubErr(s.deps.Subscription.DeleteNode(context.Background(), strings.TrimSpace(id)))
}

func (s *SubscriptionService) ImportNodesFromText(in subscription.ImportNodesInput) (subscription.ImportNodesResult, error) {
	res, err := s.deps.Subscription.ImportNodesFromText(context.Background(), in)
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) ListRoutingProfiles() ([]subscription.RoutingProfile, error) {
	res, err := s.deps.Subscription.ListRoutingProfiles(context.Background())
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) SaveRoutingProfile(in subscription.RoutingProfile) (subscription.RoutingProfile, error) {
	res, err := s.deps.Subscription.SaveRoutingProfile(context.Background(), in)
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) DeleteRoutingProfile(id string) error {
	return s.deps.scrubErr(s.deps.Subscription.DeleteRoutingProfile(context.Background(), strings.TrimSpace(id)))
}

func (s *SubscriptionService) ListSubscriptionProfiles() ([]subscription.SubscriptionProfile, error) {
	res, err := s.deps.Subscription.ListSubscriptionProfiles(context.Background())
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) SaveSubscriptionProfile(in subscription.SubscriptionProfile) (subscription.SubscriptionProfile, error) {
	res, err := s.deps.Subscription.SaveSubscriptionProfile(context.Background(), in)
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) DeleteSubscriptionProfile(id string) error {
	return s.deps.scrubErr(s.deps.Subscription.DeleteSubscriptionProfile(context.Background(), strings.TrimSpace(id)))
}

func (s *SubscriptionService) PreviewCompile(profileID string) (subscription.CompilePreviewResult, error) {
	res, err := s.deps.Subscription.PreviewCompile(context.Background(), strings.TrimSpace(profileID))
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) PublishSubscription(profileID string) (subscription.PublishResult, error) {
	res, err := s.deps.Subscription.PublishSubscription(context.Background(), strings.TrimSpace(profileID))
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) InitPublishHost(hostID string, confirmed bool) (subscription.PublishHostProbeResult, error) {
	res, err := s.deps.Subscription.InitPublishHost(context.Background(), strings.TrimSpace(hostID), "", "", confirmed)
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) RotatePublishToken(profileID string) (subscription.PublishResult, error) {
	res, err := s.deps.Subscription.RotatePublishToken(context.Background(), strings.TrimSpace(profileID))
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) RevokeSubscription(profileID string) (subscription.PublishResult, error) {
	res, err := s.deps.Subscription.RevokeSubscription(context.Background(), strings.TrimSpace(profileID))
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) ExportLocalSubscription(profileID string) (subscription.PublishResult, error) {
	res, err := s.deps.Subscription.ExportLocalSubscription(context.Background(), strings.TrimSpace(profileID), "")
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) RevealPublishURL(profileID string) (subscription.RevealedPublishURL, error) {
	res, err := s.deps.Subscription.RevealPublishURL(context.Background(), strings.TrimSpace(profileID))
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) ListPublishLogs(profileID string, limit int) ([]subscription.PublishLog, error) {
	res, err := s.deps.Subscription.ListPublishLogs(context.Background(), strings.TrimSpace(profileID), limit)
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) SimulateRoute(in subscription.SimulateRouteInput) (subscription.SimulateRouteResult, error) {
	res, err := s.deps.Subscription.SimulateRoute(context.Background(), in)
	return res, s.deps.scrubErr(err)
}

func (s *SubscriptionService) TestProfileConnectivity(profileID string) (subscription.ProfileConnectivityResult, error) {
	res, err := s.deps.Subscription.TestProfileConnectivity(context.Background(), strings.TrimSpace(profileID))
	return res, s.deps.scrubErr(err)
}
