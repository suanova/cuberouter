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
package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskRetryBackpressure(t *testing.T) {
	pool := taskRetryPool{limit: 10, pause: 8, resume: 5}
	task := pool.reserve(9)
	require.NotNil(t, task)
	other := pool.reserve(1)
	require.NotNil(t, other)
	assert.Nil(t, pool.reserve(1))
	other.Release()

	var pending []*TaskRetryBudget
	for range 8 {
		slot := task.Take()
		require.NotNil(t, slot)
		pending = append(pending, slot.Queue())
		slot.Release()
	}
	assert.Nil(t, pool.reserve(1), "pause at eight pending, even with headroom")
	// An admitted task can still refund. Moving the SQL credit into the
	// Redis queue must not briefly admit another request or charge twice.
	refund := task.Take()
	require.NotNil(t, refund)
	credit := refund.Queue()
	assert.Nil(t, refund.Queue(), "one refund cannot enqueue the same adjustment twice")
	task.Release()
	publish := credit.Queue()
	credit.Release()
	for _, slot := range pending[:4] {
		slot.Release()
	}
	assert.Nil(t, pool.reserve(1), "five remain, including the publication")
	publish.Release()
	require.NotNil(t, pool.reserve(6), "resume below five with exactly six free")
	assert.Nil(t, pool.reserve(1))
}

func TestTaskRetryAdmissionContention(t *testing.T) {
	pool := taskRetryPool{limit: 4, pause: 3, resume: 2}
	start := make(chan struct{})
	result := make(chan *TaskRetryBudget, 2)
	for range 2 {
		go func() {
			<-start
			result <- pool.reserve(3)
		}()
	}
	close(start)
	first, second := <-result, <-result
	if first == nil {
		first, second = second, first
	}
	require.NotNil(t, first)
	assert.Nil(t, second)
	leg := first.Take()
	require.NotNil(t, leg)
	leg.Release()
	retry := first.Take()
	require.NotNil(t, retry)
	first.Release()
	assert.Nil(t, pool.reserve(4), "the unfinished operation still owns a slot")
	retry.Release()
	assert.NotNil(t, pool.reserve(4))
}
