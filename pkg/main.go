// The gpx_entire executable serves both plugins: the Entire app (registry
// writes) and the nested Entire connection datasource. Grafana starts one
// process per plugin; each call names its plugin in the plugin context.
package main

import (
	"os"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/app"
	"github.com/grafana/grafana-plugin-sdk-go/backend/datasource"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/backend/tracing"
	entireapp "github.com/yesoreyeram/grafana-entire-app/pkg/app"
	"github.com/yesoreyeram/grafana-entire-app/pkg/plugin"
	"github.com/yesoreyeram/grafana-entire-app/pkg/router"
)

func main() {
	pluginID := router.PluginIDFromEnv(os.Getenv)
	backend.SetupPluginEnvironment(pluginID)
	if err := backend.SetupTracer(pluginID, tracing.Opts{}); err != nil {
		log.DefaultLogger.Error("Setting up tracing", "error", err.Error())
		os.Exit(1)
	}
	h := router.New(
		app.NewInstanceManager(entireapp.NewApp),
		datasource.NewInstanceManager(plugin.NewDatasource),
	)
	if err := backend.Manage(pluginID, backend.ServeOpts{
		CheckHealthHandler:  h,
		CallResourceHandler: h,
		QueryDataHandler:    h,
	}); err != nil {
		log.DefaultLogger.Error(err.Error())
		os.Exit(1)
	}
}
