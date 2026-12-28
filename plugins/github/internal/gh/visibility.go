package gh

import "context"

// Public 重新查询可见性。有企业内部可见性，或返回没说明是否公开时，不当作公库。
func (c *Client) Public(ctx context.Context, repo string) (bool, error) {
	var v struct {
		Private    *bool  `json:"private"`
		Visibility string `json:"visibility"`
	}
	if err := c.get(ctx, "/repos/"+repo, &v); err != nil {
		return false, err
	}
	return v.Private != nil && !*v.Private && (v.Visibility == "" || v.Visibility == "public"), nil
}
