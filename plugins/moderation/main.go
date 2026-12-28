package main

import (
	"context"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/guard"
)

func main() {
	g := guard.New()
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go g.Watch(ctx)
	g.Plugin().Serve()
}
