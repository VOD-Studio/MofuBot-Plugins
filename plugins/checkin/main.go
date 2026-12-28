package main

import (
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/checkin/internal/checkin"
)

func main() {
	checkin.New(time.Now).Serve()
}
