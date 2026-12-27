package main

import (
	"github.com/VOD-Studio/mofubot-plugins/internal/public"
	"github.com/VOD-Studio/mofubot-plugins/plugins/weather/internal/forecast"
)

func main() {
	forecast.New(public.JSON).Serve()
}
