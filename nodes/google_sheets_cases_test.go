package nodes_test

import (
	"testing"
)

// shopTab is a shop's orders: one without an address, one whose total is nothing and
// one that is not paid.
func (setup *sheetsSetup) shopTab() *fakeTab {
	return setup.fake.addTab(0, "Sheet1", 20,
		sheetsRow("order", "email", "total", "paid"),
		sheetsRow("TK-1", "sari@toko.test", 150000.0, true),
		sheetsRow("TK-2", "", 0.0, false),
		sheetsRow("TK-3", "budi@toko.test", 75000.0),
	)
}

func sheetsFilters(pairs ...any) map[string]any {
	list := []any{}
	for index := 0; index < len(pairs); index += 2 {
		list = append(list, map[string]any{"lookupColumn": pairs[index], "lookupValue": pairs[index+1]})
	}
	return map[string]any{"values": list}
}

func sheetsOrders(rows []map[string]any) []any {
	orders := []any{}
	for _, row := range rows {
		orders = append(orders, row["order"])
	}
	return orders
}

// A filter on a field that the item does not have found every row whose cell is empty:
// an order without an address, for a customer who gave none.
func TestSheetsFilterOnAValueThatIsNotThereFindsNoRow(t *testing.T) {
	missing := sheetsExpr("{{ $json.email }}")
	for name, test := range map[string]struct {
		filters map[string]any
		combine string
		item    map[string]any
		want    []any
	}{
		"a field the item lacks":      {sheetsFilters("email", missing), "AND", map[string]any{}, []any{}},
		"a field that is null":        {sheetsFilters("email", missing), "OR", map[string]any{"email": nil}, []any{}},
		"beside one that finds a row": {sheetsFilters("email", missing, "order", "TK-3"), "OR", map[string]any{}, []any{"TK-3"}},
		"and one that has to fit too": {sheetsFilters("email", missing, "order", "TK-2"), "AND", map[string]any{}, []any{}},
		"empty text is an empty cell": {sheetsFilters("email", missing), "AND", map[string]any{"email": ""}, []any{"TK-2"}},
		"so is a value left empty":    {map[string]any{"values": []any{map[string]any{"lookupColumn": "email"}}}, "AND", map[string]any{}, []any{"TK-2"}},
	} {
		t.Run(name, func(t *testing.T) {
			setup := newSheetsSetup(t)
			setup.shopTab()
			output := setup.run(t, sheetsParams("read", map[string]any{"filtersUI": test.filters, "combineFilters": test.combine}), sheetItems(test.item))
			wantJSON(t, "orders", sheetsOrders(jsonOf(output)), test.want)
		})
	}
}
