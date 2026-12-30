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
package model

import (
	"fmt"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// cleanMemberAssetLibraries trims every entry, drops blanks and duplicates, and
// returns the unique ids in their input order. Callers sort the result when a
// stable payload is needed.
func cleanMemberAssetLibraries(ids []string) []string {
	cleaned := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		trimmed := strings.TrimSpace(id)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		cleaned = append(cleaned, trimmed)
	}
	return cleaned
}

// ParseMemberAssetLibraries decodes the asset library assignments stored on an
// organization member. It never fails the caller: the empty string and JSON
// null yield nil, and a value that cannot be decoded yields nil with a log line.
// Entries are trimmed, blanks and duplicates are dropped while unique ids keep
// their stored order, ids longer than OrganizationAssetLibraryIDMaxLength are
// skipped, and a list longer than MaxMemberAssetLibrariesEntries is truncated.
func ParseMemberAssetLibraries(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return nil
	}
	var parsed []string
	if err := common.UnmarshalJsonStr(raw, &parsed); err != nil {
		common.SysError("failed to parse member asset libraries: " + err.Error())
		return nil
	}
	ids := make([]string, 0, len(parsed))
	for _, id := range cleanMemberAssetLibraries(parsed) {
		if len(id) > OrganizationAssetLibraryIDMaxLength {
			common.SysError("skipped member asset library entry with overlong library id")
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) > MaxMemberAssetLibrariesEntries {
		common.SysError(fmt.Sprintf("member asset libraries has %d entries, truncated to %d", len(ids), MaxMemberAssetLibrariesEntries))
		ids = ids[:MaxMemberAssetLibrariesEntries]
	}
	if len(ids) == 0 {
		return nil
	}
	return ids
}

// MarshalMemberAssetLibraries serializes member asset library assignments.
// Entries are trimmed, blanks and duplicates are dropped, and the result is
// sorted so the stored payload is stable. The empty list is the empty string,
// which means the member was assigned no library.
func MarshalMemberAssetLibraries(ids []string) string {
	cleaned := cleanMemberAssetLibraries(ids)
	if len(cleaned) == 0 {
		return ""
	}
	sort.Strings(cleaned)
	raw, err := common.Marshal(cleaned)
	if err != nil {
		common.SysError("failed to marshal member asset libraries: " + err.Error())
		return ""
	}
	return string(raw)
}

// ValidateMemberAssetLibraries validates member asset library assignments for
// the write path. The list may hold at most MaxMemberAssetLibrariesEntries
// entries and every entry must be non-blank and at most
// OrganizationAssetLibraryIDMaxLength bytes after trimming. The empty list is
// valid and revokes all library access.
func ValidateMemberAssetLibraries(ids []string) error {
	if len(ids) > MaxMemberAssetLibrariesEntries {
		return fmt.Errorf("too many member asset library entries: %d (max %d)", len(ids), MaxMemberAssetLibrariesEntries)
	}
	for i, id := range ids {
		libraryID := strings.TrimSpace(id)
		if libraryID == "" {
			return fmt.Errorf("member asset library entry %d: library id must not be empty", i)
		}
		if len(libraryID) > OrganizationAssetLibraryIDMaxLength {
			return fmt.Errorf("member asset library entry %d: library id too long (%d bytes, max %d): %s", i, len(libraryID), OrganizationAssetLibraryIDMaxLength, libraryID)
		}
	}
	return nil
}
