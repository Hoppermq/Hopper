// Command examples shows how to start the client SDK.
package main

import (
	"context"

	"github.com/hoppermq/hopper/pkg/client"
	"github.com/hoppermq/hopper/pkg/client/config"
	"github.com/zixyos/glog"
)

func main() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logger, err := glog.NewDefault()
	if err != nil {
		return
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		logger.ErrorContext(ctx, "load client config", "error", err)
		return
	}

	sdk, err := client.NewClient(
		client.WithConfig(cfg),
		client.WithLogger(logger),
	)
	if err != nil {
		logger.ErrorContext(ctx, "create client", "error", err)
		return
	}

	if err = sdk.Run(ctx); err != nil {
		return
	}

	if err = sdk.Stop(ctx); err != nil {
		return
	}
}
