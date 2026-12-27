package main

import (
	"github.com/VOD-Studio/mofubot-plugins/internal/public"
	"github.com/VOD-Studio/mofubot-plugins/plugins/exchange/internal/rates"
)

func main() {
	rates.New(public.JSON).Serve()
}
