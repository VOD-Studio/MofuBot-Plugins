package main

import "github.com/VOD-Studio/mofubot-plugins/plugins/rss/internal/reader"

func main() {
	reader.New().Serve()
}
