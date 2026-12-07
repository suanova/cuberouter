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

package pricesheet

import (
	"strings"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/expr-lang/expr/ast"
	"github.com/expr-lang/expr/parser"
)

// isAffineTaskExpr reports whether expr is affine in every declared numeric
// usage fact, i.e. it has the shape
//
//	constant + Σ u("<number fact>") * constant
//
// with branch conditions restricted to non-numeric facts (enum facts,
// request probes). Only affine expressions have a well-defined constant unit
// price; sampling misses piecewise rates that change beyond the sampled
// values, so nonlinear shapes are rejected structurally and the model falls
// back to "priced by expression".
func isAffineTaskExpr(expr string, schema map[string]usageSchemaField) bool {
	_, body := billingexpr.ParseExprVersion(expr)
	tree, err := parser.Parse(body)
	if err != nil {
		return false
	}
	if hasDynamicUsageKey(tree.Node) {
		return false
	}
	checker := affineChecker{schema: schema}
	return checker.affine(tree.Node)
}

// affineChecker inspects an expression tree, treating enum facts, request
// probes, and token parameters as constants.
type affineChecker struct {
	schema map[string]usageSchemaField
}

// hasNumericFact reports whether node depends on a declared numeric usage
// fact. Enum, boolean, and undeclared facts are constants with respect to
// unit-price extraction.
func (c affineChecker) hasNumericFact(node ast.Node) bool {
	return ast.Find(node, func(n ast.Node) bool {
		key, ok := usageCallKey(n)
		if !ok {
			return false
		}
		field, declared := c.schema[key]
		return declared && field.Type == "number"
	}) != nil
}

func (c affineChecker) constant(node ast.Node) bool {
	return !c.hasNumericFact(node)
}

func (c affineChecker) affine(node ast.Node) bool {
	if c.constant(node) {
		return true
	}
	switch n := node.(type) {
	case *ast.UnaryNode:
		// Negation preserves affinity; any other unary operator on a numeric
		// fact is not affine arithmetic.
		return n.Operator == "-" && c.affine(n.Node)
	case *ast.BinaryNode:
		switch n.Operator {
		case "+", "-":
			return c.affine(n.Left) && c.affine(n.Right)
		case "*":
			// A product of two fact-dependent expressions is nonlinear.
			return (c.constant(n.Left) && c.affine(n.Right)) ||
				(c.affine(n.Left) && c.constant(n.Right))
		case "/":
			// Dividing by a fact-dependent expression is nonlinear.
			return c.constant(n.Right) && c.affine(n.Left)
		default:
			// Comparisons and logical operators on a numeric fact produce a
			// step, not a price.
			return false
		}
	case *ast.ConditionalNode:
		// Branching on a numeric fact makes the price piecewise.
		if c.hasNumericFact(n.Cond) {
			return false
		}
		return c.affine(n.Exp1) && c.affine(n.Exp2)
	case *ast.CallNode:
		if key, ok := usageCallKey(n); ok {
			field, declared := c.schema[key]
			return declared && field.Type == "number"
		}
		// tier(label, body): the label is a constant selector and the body
		// must itself be affine. Every other function call on a numeric fact
		// (max, min, abs, ceil, floor, ...) is nonlinear or piecewise.
		callee, ok := n.Callee.(*ast.IdentifierNode)
		return ok && callee.Value == "tier" && len(n.Arguments) == 2 &&
			c.constant(n.Arguments[0]) && c.affine(n.Arguments[1])
	}
	return false
}

// usageCallKey returns the literal key of a u("<key>") call.
func usageCallKey(node ast.Node) (string, bool) {
	call, ok := node.(*ast.CallNode)
	if !ok || len(call.Arguments) != 1 {
		return "", false
	}
	callee, ok := call.Callee.(*ast.IdentifierNode)
	if !ok || callee.Value != "u" {
		return "", false
	}
	literal, ok := call.Arguments[0].(*ast.StringNode)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(literal.Value), true
}

// hasDynamicUsageKey reports whether any u(...) call has a non-literal
// argument; such a key cannot be classified statically.
func hasDynamicUsageKey(node ast.Node) bool {
	return ast.Find(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallNode)
		if !ok || len(call.Arguments) != 1 {
			return false
		}
		callee, ok := call.Callee.(*ast.IdentifierNode)
		if !ok || callee.Value != "u" {
			return false
		}
		_, literal := call.Arguments[0].(*ast.StringNode)
		return !literal
	}) != nil
}
