package rules

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestToPascalCase(t *testing.T) {
	tests := map[string]string{
		"order":            "Order",
		"order_item":       "OrderItem",
		"order.item-line":  "OrderItemLine",
		"_order":           "Order",
		"OrderItem":        "OrderItem",
		"ORDER":            "ORDER",
		"GRPCGateway":      "GRPCGateway",
		"order2item":       "Order2item",
		"Order_Item":       "OrderItem",
		"v1_OrderService":  "V1OrderService",
		"payment__account": "PaymentAccount",
		"":                 "",
	}
	for in, want := range tests {
		assert.Equal(t, want, toPascalCase(in), "toPascalCase(%q)", in)
	}

	// Leading and trailing spaces are intentionally part of this input.
	assert.Equal(t, "OrderItem", toPascalCase(" order item "))
}

func TestToSnakeCase(t *testing.T) {
	tests := []struct {
		in, lower, upper string
	}{
		{"orderItem", "order_item", "ORDER_ITEM"},
		{"OrderItem", "order_item", "ORDER_ITEM"},
		{"GRPCGateway", "grpc_gateway", "GRPC_GATEWAY"},
		{"orderID", "order_id", "ORDER_ID"},
		{"order2Item", "order2_item", "ORDER2_ITEM"},
		{"order2item", "order2item", "ORDER2ITEM"},
		{"Order3D", "order3d", "ORDER3D"},
		{"order__item", "order_item", "ORDER_ITEM"},
		{"order.item-line", "order_item_line", "ORDER_ITEM_LINE"},
		{"_order_", "order", "ORDER"},
		{"ORDER_ITEM", "order_item", "ORDER_ITEM"},
		{"x", "x", "X"},
		{"", "", ""},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.lower, toLowerSnakeCase(tt.in), "toLowerSnakeCase(%q)", tt.in)
		assert.Equal(t, tt.upper, toUpperSnakeCase(tt.in), "toUpperSnakeCase(%q)", tt.in)
	}
}

func TestNamingChecks(t *testing.T) {
	pascal := map[string]bool{
		"Order": true, "ORDER": true, "GRPCGateway": true, "Order2item": true, "Ads360Report": true,
		"Order_Item": false, "ORDER_ITEM": false, "_Order": false, "order": false,
	}
	for name, ok := range pascal {
		assert.Equal(t, ok, toPascalCase(name) == name, "PascalCase check for %q", name)
	}
	lowerSnake := map[string]bool{
		"order_item": true, "order2item": true,
		"order_": false, "order__item": false, "orderItem": false, "_order": false,
	}
	for name, ok := range lowerSnake {
		assert.Equal(t, ok, toLowerSnakeCase(name) == name, "lower_snake_case check for %q", name)
	}
}
