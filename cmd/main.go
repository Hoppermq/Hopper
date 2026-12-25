// Command hopper is the entrypoint of the Hopper message broker. It loads the
// configuration, wires every component into the application, and hands the whole
// thing to the service loader, which owns the process lifecycle.
package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"

	"github.com/hoppermq/hopper/internal/application"
	"github.com/hoppermq/hopper/internal/common"
	"github.com/hoppermq/hopper/internal/events"
	"github.com/hoppermq/hopper/internal/http"
	"github.com/hoppermq/hopper/internal/http/routes"
	"github.com/hoppermq/hopper/internal/mq"
	"github.com/hoppermq/hopper/internal/mq/core"
	"github.com/hoppermq/hopper/internal/mq/core/client"
	"github.com/hoppermq/hopper/internal/mq/core/protocol/container"
	"github.com/hoppermq/hopper/internal/mq/core/protocol/frames"
	"github.com/hoppermq/hopper/internal/mq/core/protocol/serializer"
	"github.com/hoppermq/hopper/internal/mq/transport/tcp"
	"github.com/hoppermq/hopper/internal/ui/handlers"
	uiroutes "github.com/hoppermq/hopper/internal/ui/routes"
	"github.com/zixyos/giniservice/telemetry"
	"github.com/zixyos/glog"
	serviceloader "github.com/zixyos/goloader/service"
)

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}

	if err = telemetry.Init(
		ctx,
		cfg.Service.Name,
		cfg.Service.Version,
		cfg.HTTP.Telemetry,
	); err != nil {
		return fmt.Errorf("init telemetry: %w", err)
	}

	logger, err := glog.New(
		glog.WithLevel(slog.LevelDebug),
		glog.WithTextFormat(),
		glog.WithTimeStamp(),
		glog.WithReportCaller(),
		glog.WithStyle(
			glog.WithErrorStyle(),
		),
		glog.WithHandler(
			telemetry.LogHandler(cfg.Service.Name),
		),
	)
	if err != nil {
		return fmt.Errorf("create logger: %w", err)
	}

	logger.InfoContext(ctx, "application starting",
		"name", cfg.Service.Name,
		"version", cfg.Service.Version,
	)

	eventBus, err := events.NewEventBus(events.WithConfig(&cfg.EventBus))
	if err != nil {
		return fmt.Errorf("create event bus: %w", err)
	}

	tcpTransport, err := tcp.NewTCP(
		tcp.WithLogger(logger),
		tcp.WithConfig(&cfg.TCP),
		tcp.WithEventBus(eventBus),
	)
	if err != nil {
		return fmt.Errorf("create tcp transport: %w", err)
	}

	bufferPool := common.NewPool(func() *bytes.Buffer { return &bytes.Buffer{} })

	broker, err := core.NewBroker(
		core.WithLogger(logger),
		core.WithEventBus(eventBus),
		core.WithGenerator(common.GenerateIdentifier),
		core.WithSerializer(serializer.NewSerializer(bufferPool)),
		core.WithFrameManager(&frames.FrameManager{}),
		core.WithClientManager(client.NewManager(common.GenerateIdentifier)),
		core.WithContainerManager(container.NewContainerManager()),
	)
	if err != nil {
		return fmt.Errorf("create broker: %w", err)
	}

	hopperMQService, err := mq.New(
		mq.WithLogger(logger),
		mq.WithBroker(broker),
		mq.WithTransport(tcpTransport),
	)
	if err != nil {
		return fmt.Errorf("create mq service: %w", err)
	}

	httpServer, err := http.NewServer(
		http.WithLogger(logger),
		http.WithConfig(&cfg.HTTP),
		http.WithRoutes(routes.BaseRoutes()),
	)
	if err != nil {
		return fmt.Errorf("create http server: %w", err)
	}

	pingStream := handlers.NewPingStream()

	uiServer, err := http.NewServer(
		http.WithLogger(logger),
		http.WithConfig(&cfg.UI),
		http.WithRoutes(uiroutes.Routes(pingStream)),
		http.WithOnStop(pingStream.Close),
	)
	if err != nil {
		return fmt.Errorf("create ui server: %w", err)
	}

	app, err := application.New(
		application.WithLogger(logger),
		application.WithService(hopperMQService, httpServer, uiServer),
	)
	if err != nil {
		return fmt.Errorf("create application: %w", err)
	}

	if err = serviceloader.New(
		serviceloader.WithIdentifier(cfg.Service.Name, cfg.Service.Version),
		serviceloader.WithLogger(logger),
		serviceloader.WithService(app),
		serviceloader.WithGenerator(common.ServiceIDGenerator),
	).Run(ctx); err != nil {
		return fmt.Errorf("run application: %w", err)
	}

	return nil
}
