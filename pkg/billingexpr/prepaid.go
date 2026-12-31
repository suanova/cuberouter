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
package billingexpr

import (
	"errors"
	"math"

	"github.com/expr-lang/expr/ast"
)

// PrepaidUpperBound uses the same cached expression as settlement. It bounds
// the charge for 0..prompt input and 0..completion aggregate output tokens.
// Conditions need not be monotonic or stable across attempts: both branches
// have to be safe, even when the current estimate selects the cheaper one.
func PrepaidUpperBound(expression string, prompt, completion int) (float64, error) {
	program, err := CompileFromCache(expression)
	if err != nil {
		return 0, err
	}
	limit := tokenBounds{input: float64(prompt), output: float64(completion)}
	amount := limit.upper(program.Node())
	if prompt < 0 || completion < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 {
		return 0, errors.New("billing expression has no supported prepaid upper bound")
	}
	return amount, nil
}

type tokenBounds struct {
	input, output float64
}

// Only nonnegative operands are admitted. NaN propagates through arithmetic
// and math.Max/Min, so even an unreachable unsupported branch fails closed.
func (b tokenBounds) upper(node ast.Node) float64 {
	if n, ok := requestRuleNumber(node); ok && n >= 0 {
		return n
	}
	switch n := node.(type) {
	case *ast.IdentifierNode:
		switch n.Value {
		case "p", "len", "cr", "cc", "cc1h", "img", "ai":
			return b.input
		case "c", "img_o", "ao":
			return b.output
		}
	case *ast.ConditionalNode:
		return math.Max(b.upper(n.Exp1), b.upper(n.Exp2))
	case *ast.BinaryNode:
		switch n.Operator {
		case "+":
			return b.upper(n.Left) + b.upper(n.Right)
		case "*":
			return b.upper(n.Left) * b.upper(n.Right)
		case "/":
			if divisor, ok := requestRuleNumber(n.Right); ok && divisor > 0 {
				return b.upper(n.Left) / divisor
			}
		}
	case *ast.CallNode:
		fn, ok := n.Callee.(*ast.IdentifierNode)
		if !ok {
			return math.NaN()
		}
		args := n.Arguments
		switch fn.Value {
		case "tier":
			if len(args) == 2 {
				return b.upper(args[1])
			}
		case requestRuleTraceFunction, requestRuleTraceIntFunction:
			if len(args) == 3 {
				return math.Max(1, b.upper(args[2]))
			}
		case "min", "max":
			if len(args) == 2 {
				a, c := b.upper(args[0]), b.upper(args[1])
				if fn.Value == "min" {
					return math.Min(a, c)
				}
				return math.Max(a, c)
			}
		case "ceil", "floor", "abs":
			if len(args) == 1 {
				value := b.upper(args[0])
				if fn.Value == "ceil" {
					return math.Ceil(value)
				}
				if fn.Value == "floor" {
					return math.Floor(value)
				}
				return value
			}
		}
	}
	return math.NaN()
}
