package main

import (
	"context"
	"log/slog"

	"github.com/mark3labs/mcp-go/server"

	mcpserver "simpleAI/internal/mcp"
	"simpleAI/internal/mcppublic"
	"simpleAI/internal/plugin"
	"simpleAI/internal/tools"
	"simpleAI/internal/web"
)

func runMCPPublic(ctx context.Context, logger *slog.Logger, registry *plugin.Registry) error {
	cfg, err := mcppublic.ConfigFromEnv(tools.MCPAddr(), web.ConfigFromEnv().Addr)
	if err != nil || !cfg.Enabled {
		return err
	}
	mcp := server.NewStreamableHTTPServer(mcpserver.Build(registry, "simpleai", "1.0.0"),
		server.WithStateLess(true), server.WithDisableStreaming(true))
	entry, err := mcppublic.New(cfg, mcp, logger)
	if err != nil {
		return err
	}
	return entry.Run(ctx)
}
