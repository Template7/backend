package cache

import (
	"context"
)

func (c *client) SetUserActivationCode(ctx context.Context, userId string, code string) error {
	return c.core.Set(ctx, activationCodeKey(userId), code, activationCodeTtl).Err()
}

func (c *client) GetUserActivationCode(ctx context.Context, userId string) (string, error) {
	return c.core.Get(ctx, activationCodeKey(userId)).Result()
}

func (c *client) DeleteUserActivationCode(ctx context.Context, userId string) error {
	return c.core.Del(ctx, activationCodeKey(userId)).Err()
}

func activationCodeKey(userId string) string {
	return cacheKeyUserActivationCode + ":" + userId
}
