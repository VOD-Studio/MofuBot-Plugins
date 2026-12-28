package main

import "github.com/VOD-Studio/mofubot-plugins/plugins/raffle/internal/raffle"

func main() {
	raffle.New().Serve()
}
