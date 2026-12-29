package storage

import (
	"context"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// Each 逐条列出，f 返回假时停下。
func Each[T any](ctx context.Context, host *plugin.Host, c plugin.Collection[T], prefix string, f func(plugin.Entry[T]) bool) error {
	after := ""
	for {
		list, next, err := c.List(ctx, host, prefix, after)
		if err != nil {
			return err
		}
		for _, e := range list {
			if !f(e) {
				return nil
			}
		}
		if after = next; after == "" {
			return nil
		}
	}
}
