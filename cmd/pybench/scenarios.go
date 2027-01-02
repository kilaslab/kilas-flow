package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kilaslab/kilas-flow/internal/jsrun"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// scenario is one piece of work, written twice: as somebody would in Python
// and as somebody would in JavaScript.
type scenario struct {
	name, python, javascript string
	items                    []workflow.Item
	mode                     jsrun.Mode
	fails                    bool
}

var cities = []string{"Jakarta", "Bandung", "Medan", "Surabaya", "Makassar"}

func rows(count int) []workflow.Item {
	items := make([]workflow.Item, count)
	for index := range items {
		mixed := (index*7919 + 13) % 10007
		items[index] = workflow.Item{JSON: map[string]any{
			"id": index, "name": fmt.Sprintf("Customer %d", mixed), "city": cities[mixed%5], "price": float64(mixed%400)*250 + 500,
			"quantity": mixed%9 + 1, "active": mixed%3 != 0, "email": fmt.Sprintf("Customer.%d@Example.com", mixed),
			"created": time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(mixed) * time.Hour).Format("2006-01-02T15:04:05Z"),
		}}
	}
	return items
}

func payloads(count int) []workflow.Item {
	items := rows(count)
	for _, item := range items {
		body, _ := json.Marshal(map[string]any{"order": item.JSON, "lines": []any{map[string]any{"sku": "A-1", "qty": 2, "price": 15000}, map[string]any{"sku": "B-7", "qty": 1, "price": 42000}}, "note": "terima kasih"})
		item.JSON["body"] = string(body)
	}
	return items
}

func wide(count, size int) []workflow.Item {
	items := rows(count)
	for _, item := range items {
		item.JSON["text"] = strings.Repeat("halo dunia ", size/11)
	}
	return items
}

const (
	pySort = `rows = [i["json"] for i in _items if i["json"]["active"] and i["json"]["price"] > 20000]
rows.sort(key=lambda r: (-r["price"], r["id"]))
return [{"json": {"id": r["id"], "name": r["name"], "total": r["price"] * r["quantity"]}} for r in rows]`
	jsSort = `const rows = $input.all().map(i => i.json).filter(r => r.active && r.price > 20000)
rows.sort((a, b) => b.price - a.price || a.id - b.id)
return rows.map(r => ({ json: { id: r.id, name: r.name, total: r.price * r.quantity } }))`
	pyGroup = `groups = {}
for item in _items:
    row = item["json"]
    group = groups.setdefault(row["city"], {"city": row["city"], "orders": 0, "revenue": 0})
    group["orders"] += 1
    group["revenue"] += row["price"] * row["quantity"]
return [{"json": g} for g in sorted(groups.values(), key=lambda g: g["city"])]`
	jsGroup = `const groups = {}
for (const item of $input.all()) {
  const row = item.json
  const group = groups[row.city] || (groups[row.city] = { city: row.city, orders: 0, revenue: 0 })
  group.orders += 1
  group.revenue += row.price * row.quantity
}
return Object.values(groups).sort((a, b) => a.city < b.city ? -1 : 1).map(g => ({ json: g }))`
)

func scenarios() []scenario {
	return []scenario{
		{name: "map-1", items: rows(1),
			python:     `return [{"json": {**i["json"], "checked": True}} for i in _items]`,
			javascript: `return $input.all().map(i => ({ json: { ...i.json, checked: true } }))`},
		{name: "map-100", items: rows(100),
			python:     `return [{"json": {**i["json"], "total": i["json"]["price"] * i["json"]["quantity"]}} for i in _items]`,
			javascript: `return $input.all().map(i => ({ json: { ...i.json, total: i.json.price * i.json.quantity } }))`},
		{name: "filter-sort-1k", items: rows(1000), python: pySort, javascript: jsSort},
		{name: "filter-sort-20k", items: rows(20000), python: pySort, javascript: jsSort},
		{name: "group-sum-1k", items: rows(1000), python: pyGroup, javascript: jsGroup},
		{name: "group-sum-50k", items: rows(50000), python: pyGroup, javascript: jsGroup},
		{name: "regex-1k", items: rows(1000),
			python: `import re
pattern = re.compile(r"^(\w+)\.(\d+)@(\w+)\.com$", re.I)
out = []
for item in _items:
    found = pattern.match(item["json"]["email"].strip())
    slug = re.sub(r"[^a-z0-9]+", "-", item["json"]["name"].lower()).strip("-")
    out.append({"json": {"user": found.group(1).upper(), "number": int(found.group(2)), "domain": found.group(3).lower(), "slug": slug}})
return out`,
			javascript: `const pattern = /^(\w+)\.(\d+)@(\w+)\.com$/i
const out = []
for (const item of $input.all()) {
  const found = pattern.exec(item.json.email.trim())
  const slug = item.json.name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '')
  out.push({ json: { user: found[1].toUpperCase(), number: parseInt(found[2], 10), domain: found[3].toLowerCase(), slug } })
}
return out`},
		{name: "json-1k", items: payloads(1000),
			python: `import json
out = []
for item in _items:
    body = json.loads(item["json"]["body"])
    body["total"] = sum(l["qty"] * l["price"] for l in body["lines"])
    out.append({"json": {"id": item["json"]["id"], "size": len(json.dumps(body, separators=(",", ":"))) , "total": body["total"]}})
return out`,
			javascript: `const out = []
for (const item of $input.all()) {
  const body = JSON.parse(item.json.body)
  body.total = body.lines.reduce((sum, l) => sum + l.qty * l.price, 0)
  out.push({ json: { id: item.json.id, size: JSON.stringify(body).length, total: body.total } })
}
return out`},
		{name: "dates-1k", items: rows(1000),
			python: `from datetime import datetime, timedelta
out = []
for item in _items:
    at = datetime.fromisoformat(item["json"]["created"])
    due = at + timedelta(days=14)
    out.append({"json": {"due": due.strftime("%Y-%m-%d"), "weekday": (due.weekday() + 1) % 7, "epoch": int(at.timestamp())}})
return out`,
			javascript: `const out = []
for (const item of $input.all()) {
  const at = new Date(item.json.created)
  const due = new Date(at.getTime() + 14 * 86400000)
  out.push({ json: { due: due.toISOString().slice(0, 10), weekday: due.getUTCDay(), epoch: Math.floor(at.getTime() / 1000) } })
}
return out`},
		{name: "sha256-1k", items: rows(1000),
			python: `import hashlib
return [{"json": {"hash": hashlib.sha256((i["json"]["email"] + str(i["json"]["id"])).encode()).hexdigest()}} for i in _items]`,
			javascript: `const crypto = require('crypto')
return $input.all().map(i => ({ json: { hash: crypto.createHash('sha256').update(i.json.email + i.json.id).digest('hex') } }))`},
		{name: "loop-1m", items: rows(1),
			python: `total = 0
for i in range(1, 1000001):
    total = (total + i * i % 7) % 1000003
return [{"json": {"total": total}}]`,
			javascript: `let total = 0
for (let i = 1; i <= 1000000; i++) total = (total + i * i % 7) % 1000003
return [{ json: { total } }]`},
		{name: "fib-24", items: rows(1),
			python: `def fib(n):
    return n if n < 2 else fib(n - 1) + fib(n - 2)
return [{"json": {"fib": fib(24)}}]`,
			javascript: `function fib(n) { return n < 2 ? n : fib(n - 1) + fib(n - 2) }
return [{ json: { fib: fib(24) } }]`},
		{name: "big-items-4mb", items: wide(2000, 2000),
			python:     `return [{"json": {**i["json"], "length": len(i["json"]["text"])}} for i in _items]`,
			javascript: `return $input.all().map(i => ({ json: { ...i.json, length: i.json.text.length } }))`},
		{name: "per-item-200", items: rows(200), mode: jsrun.ModeEachItem,
			python:     `return {"json": {"name": _item["json"]["name"].upper(), "total": _item["json"]["price"] * _item["json"]["quantity"]}}`,
			javascript: `return { json: { name: $json.name.toUpperCase(), total: $json.price * $json.quantity } }`},
		{name: "error", items: rows(1), fails: true,
			python: `total = 1
raise ValueError("stok habis")`,
			javascript: `const total = 1
throw new Error("stok habis")`},
	}
}
