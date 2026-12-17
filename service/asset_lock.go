/*
Copyright (C) 2023-2026 QuantumNous
Copyright (C) 2026 CubeRouter

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
package service

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
)

const (
	assetDefaultGroupRedisLockPrefix = "asset:default-group-lock:"
	assetDefaultGroupRedisLockTTL    = 30 * time.Second
	assetDefaultGroupRedisLockWait   = 3 * time.Second
	assetDefaultGroupRedisLockPoll   = 50 * time.Millisecond
)

var releaseAssetDefaultGroupLockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

// acquireAssetDefaultGroupRedisLock coordinates default-group creation across
// replicas when Redis is available. It returns (nil, nil) when Redis is
// disabled or a Redis error occurs, in which case callers fall back to the
// in-process gate plus the database unique key.
func acquireAssetDefaultGroupRedisLock(ctx context.Context, cacheKey string) (func(), error) {
	if !common.RedisEnabled || common.RDB == nil {
		return nil, nil
	}
	redisKey := assetDefaultGroupRedisLockPrefix + cacheKey
	token := uuid.NewString()
	waitCtx, cancel := context.WithTimeout(ctx, assetDefaultGroupRedisLockWait)
	defer cancel()
	for {
		acquired, err := common.RDB.SetNX(waitCtx, redisKey, token, assetDefaultGroupRedisLockTTL).Result()
		if err != nil {
			common.SysError("asset default group redis lock failed, falling back to in-process gate: " + err.Error())
			return nil, nil
		}
		if acquired {
			return func() {
				releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer releaseCancel()
				_ = releaseAssetDefaultGroupLockScript.Run(releaseCtx, common.RDB, []string{redisKey}, token).Err()
			}, nil
		}
		timer := time.NewTimer(assetDefaultGroupRedisLockPoll)
		select {
		case <-timer.C:
		case <-waitCtx.Done():
			timer.Stop()
			return nil, waitCtx.Err()
		}
	}
}
