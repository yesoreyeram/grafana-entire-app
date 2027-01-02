package plugin

import (
	"context"
	"reflect"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/datasource"
	"github.com/grafana/grafana-plugin-sdk-go/backend/instancemgmt"
)

// NewInstanceManager returns the manager that creates, reuses and replaces the
// connections fn builds. It is the SDK's, except that it also notices a change
// saved within a second of the one before (AUTH-NFR-10).
func NewInstanceManager(fn datasource.InstanceFactoryFunc) instancemgmt.InstanceManager {
	return instancemgmt.NewInstanceManagerWrapper(connectionProvider{datasource.NewInstanceProvider(fn)})
}

// connectionProvider replaces a connection when its settings differ, not only
// when their time of change does. Grafana stores that time in whole seconds, so
// with the SDK's provider alone a second save in the same second went unnoticed
// and the connection kept sending the secret that was just replaced.
type connectionProvider struct {
	instancemgmt.InstanceProvider
}

// NeedsUpdate reports whether cached was built from other settings than pc has.
func (p connectionProvider) NeedsUpdate(ctx context.Context, pc backend.PluginContext, cached instancemgmt.CachedInstance) bool {
	return p.InstanceProvider.NeedsUpdate(ctx, pc, cached) ||
		!sameSettings(pc.DataSourceInstanceSettings, cached.PluginContext.DataSourceInstanceSettings)
}

// sameSettings compares everything but the time of change, which the SDK
// compares. It covers the whole struct, so fields a later SDK adds count too.
func sameSettings(a, b *backend.DataSourceInstanceSettings) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.Updated, y.Updated = time.Time{}, time.Time{}
	return reflect.DeepEqual(x, y)
}
