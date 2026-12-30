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
package ratelimit

import (
	"context"
	"errors"

	"github.com/go-redis/redis/v8"
)

// Each in-flight lease owns one hash field. Write absolute amounts so a
// transport replay cannot apply the same delta twice. Close drops the field
// but keeps the settled total until the original window expires.
var applyScript = redis.NewScript(`
local op, id = ARGV[1], ARGV[2]
local denied, totals, amounts = {}, {}, {}
for i,key in ipairs(KEYS) do
 local offset = 3*(i-1)+2
 local amount = tonumber(ARGV[offset+1])
 local limit = tonumber(ARGV[offset+2])
 local old = redis.call('HGET',key,id)
 if op=='renew' and not old then return redis.error_reply('missing rate limit reservation') end
 if op=='reserve' or old then
  local used = tonumber(redis.call('HGET',key,'used') or '0')
  local delta = amount - tonumber(old or '0')
  if (op=='reserve' or op=='retry' or op=='renew') and delta>0 and used+delta>limit then
   table.insert(denied,i)
  end
  totals[i]=math.min(4503599627370496,used+delta)
  amounts[i]=amount
 end
end
if #denied>0 then return denied end
for i,key in ipairs(KEYS) do
 if totals[i] then
  redis.call('HSET',key,'used',string.format('%.0f',totals[i]))
  if op=='close' then
   redis.call('HDEL',key,id)
  else
   redis.call('HSET',key,id,string.format('%.0f',amounts[i]))
  end
  if op=='reserve' then redis.call('EXPIREAT',key,ARGV[3*i+2]) end
 end
end
return denied
`)

func (l *Lease) redisApply(ctx context.Context, now int64, op string, tokens, rpm int64) (*Denial, error) {
	var keys []string
	var items []allocation
	args := []any{op, l.id}
	for _, item := range l.items {
		if item.end <= now {
			continue
		}
		amount := tokens
		if item.rule.Metric == Requests {
			amount = rpm
		}
		keys = append(keys, item.key)
		items = append(items, item)
		args = append(args, amount, item.rule.Limit, item.end)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	result, err := applyScript.Run(ctx, l.engine.client, keys, args...).Slice()
	if err != nil || len(result) == 0 {
		return nil, err
	}
	deny := &Denial{}
	for _, v := range result {
		index, ok := v.(int64)
		if !ok || index < 1 || index > int64(len(items)) {
			return nil, errors.New("invalid rate limit reply")
		}
		item := items[index-1]
		deny.Rules = append(deny.Rules, item.rule)
		deny.RetryAfter = max(deny.RetryAfter, item.end-now)
	}
	return deny, nil
}
