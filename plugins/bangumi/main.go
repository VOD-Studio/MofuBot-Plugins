package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/bangumi/internal/anime"
	"github.com/VOD-Studio/mofubot-plugins/plugins/bangumi/internal/bilibili"
)

func main() {
	newPlugin().Serve()
}

func newPlugin() *plugin.Plugin {
	p := &plugin.Plugin{}
	initAnime := anime.Register(p)
	initBili := bilibili.Register(p)
	p.Init = func(ctx context.Context, host *plugin.Host, params plugin.InitializeParams) error {
		if params.DataDir == "" {
			return errors.New("缺少插件数据目录")
		}
		root := params.DataDir
		for _, name := range []string{"anime", "bilibili"} {
			if err := os.MkdirAll(filepath.Join(root, name), 0o700); err != nil {
				return errors.New("无法创建追番助手数据目录")
			}
		}
		params.DataDir = filepath.Join(root, "anime")
		if err := initAnime(ctx, host, params); err != nil {
			return err
		}
		params.DataDir = filepath.Join(root, "bilibili")
		return initBili(ctx, host, params)
	}
	return p
}
