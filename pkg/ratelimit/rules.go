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
// Package ratelimit selects the limits that apply to a relay request.
package ratelimit

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

type SubjectType string
type ResourceType string
type Metric string

const (
	// Defaulted and client-supplied output limits share the same safe bound.
	MaxOutputTokens = math.MaxInt32 / 2

	User SubjectType = "user"
	// Reserved for future scopes. Neither is accepted by Rule.Validate.
	Organization SubjectType = "organization"
	Project      SubjectType = "project"

	Model ResourceType = "model"

	Requests Metric = "requests"
	Tokens   Metric = "tokens"
)

type Subject struct {
	Type SubjectType
	ID   int
}

type Resource struct {
	Type ResourceType
	ID   string
}

// A zero Subject or Resource leaves that dimension unconstrained.
type Rule struct {
	ID       int
	Subject  Subject
	Resource Resource
	Metric   Metric
	Window   time.Duration
	Limit    int64
	Enabled  bool
}

// Validate checks a rule before it has been assigned a persistent ID.
func (r Rule) Validate() error {
	if r.Subject == (Subject{}) && r.Resource == (Resource{}) {
		return errors.New("a rate limit requires a user or a model")
	}
	if r.Subject != (Subject{}) && (r.Subject.Type != User || r.Subject.ID <= 0) {
		return errors.New("expected a user with a positive ID")
	}
	if r.Resource != (Resource{}) && (r.Resource.Type != Model || strings.TrimSpace(r.Resource.ID) == "") {
		return errors.New("expected a model with a nonblank name")
	}
	if r.Metric != Requests && r.Metric != Tokens {
		return errors.New("expected requests or tokens")
	}
	if r.Window <= 0 || r.Limit <= 0 {
		return errors.New("rate limit window and limit must be positive")
	}
	return nil
}

type scope struct {
	subject  Subject
	resource Resource
}

// RuleSet is a read-only snapshot shared by admission and rule previews.
type RuleSet struct {
	byScope map[scope][]Rule
}

func NewRuleSet(rules []Rule) (*RuleSet, error) {
	set := &RuleSet{byScope: make(map[scope][]Rule)}
	seen := make(map[int]bool, len(rules))
	for _, rule := range rules {
		if rule.ID <= 0 || seen[rule.ID] {
			return nil, fmt.Errorf("invalid or duplicate rate limit ID %d", rule.ID)
		}
		seen[rule.ID] = true
		if err := rule.Validate(); err != nil {
			return nil, fmt.Errorf("rate limit %d: %w", rule.ID, err)
		}
		if !rule.Enabled {
			continue
		}
		key := scope{rule.Subject, rule.Resource}
		set.byScope[key] = append(set.byScope[key], rule)
	}
	return set, nil
}

// Match returns every applicable rule for the authenticated actor and the
// public model name, before upstream remapping. All must pass independently.
func (s *RuleSet) Match(actorUserID int, publicModel string) []Rule {
	user := Subject{Type: User, ID: actorUserID}
	model := Resource{Type: Model, ID: publicModel}
	var matches []Rule
	matches = append(matches, s.byScope[scope{subject: user}]...)
	matches = append(matches, s.byScope[scope{resource: model}]...)
	return append(matches, s.byScope[scope{subject: user, resource: model}]...)
}
