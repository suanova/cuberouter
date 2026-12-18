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
	"container/list"
	"context"
	"errors"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

const (
	assetAccessCacheCapacity = 4096
	assetAccessCacheTTL      = 60 * time.Second
)

type assetAccessEntry struct {
	userID    int
	status    string
	libraryID string
}

type assetAccessCacheNode struct {
	key       string
	value     assetAccessEntry
	expiresAt time.Time
}

type assetAccessCacheStore struct {
	capacity   int
	ttl        time.Duration
	now        func() time.Time
	mu         sync.Mutex
	entries    map[string]*list.Element
	order      *list.List
	generation uint64
}

func newAssetAccessCacheStore(capacity int, ttl time.Duration, now func() time.Time) *assetAccessCacheStore {
	if now == nil {
		now = time.Now
	}
	return &assetAccessCacheStore{
		capacity: capacity,
		ttl:      ttl,
		now:      now,
		entries:  make(map[string]*list.Element),
		order:    list.New(),
	}
}

var assetAccessCache = newAssetAccessCacheStore(assetAccessCacheCapacity, assetAccessCacheTTL, time.Now)

func (s *assetAccessCacheStore) get(key string) (assetAccessEntry, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	element, ok := s.entries[key]
	if !ok {
		return assetAccessEntry{}, false
	}
	node := element.Value.(*assetAccessCacheNode)
	if s.now().After(node.expiresAt) {
		s.order.Remove(element)
		delete(s.entries, key)
		return assetAccessEntry{}, false
	}
	s.order.MoveToFront(element)
	return node.value, true
}

func (s *assetAccessCacheStore) putIfUnchanged(key string, value assetAccessEntry, generation uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.generation != generation {
		return
	}
	expiresAt := s.now().Add(s.ttl)
	if element, ok := s.entries[key]; ok {
		node := element.Value.(*assetAccessCacheNode)
		node.value = value
		node.expiresAt = expiresAt
		s.order.MoveToFront(element)
		return
	}
	element := s.order.PushFront(&assetAccessCacheNode{key: key, value: value, expiresAt: expiresAt})
	s.entries[key] = element
	for len(s.entries) > s.capacity {
		back := s.order.Back()
		if back == nil {
			break
		}
		removed := back.Value.(*assetAccessCacheNode)
		s.order.Remove(back)
		delete(s.entries, removed.key)
	}
}

func (s *assetAccessCacheStore) generationSnapshot() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

func (s *assetAccessCacheStore) delete(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	element, ok := s.entries[key]
	if !ok {
		return
	}
	s.order.Remove(element)
	delete(s.entries, key)
}

func LookupAssetAccess(ctx context.Context, providerAssetId string) (userID int, status string, found bool, err error) {
	userID, status, _, found, err = LookupAssetAccessWithLibrary(ctx, providerAssetId)
	return userID, status, found, err
}

func LookupAssetAccessWithLibrary(ctx context.Context, providerAssetId string) (userID int, status, libraryID string, found bool, err error) {
	if entry, ok := assetAccessCache.get(providerAssetId); ok {
		return entry.userID, entry.status, entry.libraryID, true, nil
	}
	generation := assetAccessCache.generationSnapshot()
	asset, err := model.GetAssetByProviderId(providerAssetId)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, "", "", false, nil
		}
		return 0, "", "", false, err
	}
	entry := assetAccessEntry{
		userID:    asset.UserId,
		status:    asset.Status,
		libraryID: effectiveAssetLibraryKey(asset.LibraryId),
	}
	assetAccessCache.putIfUnchanged(providerAssetId, entry, generation)
	return entry.userID, entry.status, entry.libraryID, true, nil
}

func InvalidateAssetAccess(providerAssetId string) {
	assetAccessCache.delete(providerAssetId)
}
