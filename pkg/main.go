// The gpx_entire executable serves both plugins: the Entire app (registry
// writes) and the nested Entire connection datasource. Grafana starts one
// process per plugin; each call names its plugin in the plugin context.
package main

import (
	"context"
	"os"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/app"
	"github.com/grafana/grafana-plugin-sdk-go/backend/datasource"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/backend/tracing"
	entireapp "github.com/yesoreyeram/grafana-entire-app/pkg/app"
	"github.com/yesoreyeram/grafana-entire-app/pkg/plugin"
	"github.com/yesoreyeram/grafana-entire-app/pkg/router"
)

// shutdownTimeout bounds closing connections after Grafana stops the plugin:
// Grafana kills the process 2 s after asking it to stop.
const shutdownTimeout = 1500 * time.Millisecond

func main() {
	os.Exit(run())
}

// run serves the plugin until Grafana stops it, then closes every connection
// (REL-NFR-02). It returns the process exit code.
func run() int {
	pluginID := router.PluginIDFromEnv(os.Getenv)
	backend.SetupPluginEnvironment(pluginID)
	if err := backend.SetupTracer(pluginID, tracing.Opts{}); err != nil {
		log.DefaultLogger.Error("Setting up tracing", "error", err.Error())
		return 1
	}
	defer closeConnections()
	h := router.New(
		app.NewInstanceManager(entireapp.NewApp),
		datasource.NewInstanceManager(plugin.NewDatasource),
	)
	if err := backend.Manage(pluginID, backend.ServeOpts{
		CheckHealthHandler:  h,
		CallResourceHandler: h,
		QueryDataHandler:    h,
	}); err != nil {
		log.DefaultLogger.Error("Serving the plugin", "error", err.Error())
		return 1
	}
	return 0
}

// closeConnections releases the HTTP clients and SQL pools of every live
// connection, within shutdownTimeout.
func closeConnections() {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	n, err := plugin.Shutdown(ctx)
	if err != nil {
		log.DefaultLogger.Warn("Closing connections on shutdown", "connections", n, "error", err.Error())
		return
	}
	log.DefaultLogger.Info("Closed connections on shutdown", "connections", n)
}
