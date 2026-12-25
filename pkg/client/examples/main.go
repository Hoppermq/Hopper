// Command examples shows how to start the client SDK.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/hoppermq/hopper/pkg/client"
	"github.com/hoppermq/hopper/pkg/client/config"
	"github.com/zixyos/glog"
)

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger, err := glog.NewDefault()
	if err != nil {
		return fmt.Errorf("create logger: %w", err)
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	sdk, err := client.NewClient(
		client.WithConfig(cfg),
		client.WithLogger(logger),
	)
	if err != nil {
		return fmt.Errorf("create client: %w", err)
	}

	if err = sdk.Run(ctx); err != nil {
		return fmt.Errorf("run client: %w", err)
	}

	<-ctx.Done()

	if err = sdk.Stop(context.WithoutCancel(ctx)); err != nil {
		return fmt.Errorf("stop client: %w", err)
	}

	return nil
}
