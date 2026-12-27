package main

import "github.com/VOD-Studio/mofubot-plugins/plugins/slacking/internal/countdown"

func main() {
	countdown.New().Serve()
}
