package goja

import "github.com/dop251/goja/unistring"

// propMapSmall is how many properties an object holds in a list. Most objects
// have a handful, and for those a list is both quicker to fill and to search
// than a map, and a fraction of its size.
const propMapSmall = 8

// propMap holds an object's own string-keyed properties: in a list while they
// are few, in a map once they are not. A property may be there with a nil
// value, which is how a templated object marks one that was deleted.
type propMap struct {
	few  []propEntry
	many map[unistring.String]Value
}

type propEntry struct {
	name  unistring.String
	value Value
}

// at returns a property's value, or nil when there is none.
func (m *propMap) at(name unistring.String) Value {
	if m.many != nil {
		return m.many[name]
	}
	for i := range m.few {
		if e := &m.few[i]; e.name == name {
			return e.value
		}
	}
	return nil
}

func (m *propMap) lookup(name unistring.String) (value Value, exists bool) {
	if m.many != nil {
		value, exists = m.many[name]
		return
	}
	for i := range m.few {
		if e := &m.few[i]; e.name == name {
			return e.value, true
		}
	}
	return nil, false
}

func (m *propMap) set(name unistring.String, value Value) {
	if m.many != nil {
		m.many[name] = value
		return
	}
	for i := range m.few {
		if e := &m.few[i]; e.name == name {
			e.value = value
			return
		}
	}
	switch n := len(m.few); {
	case n < cap(m.few):
		m.few = m.few[:n+1]
		m.few[n] = propEntry{name, value}
	case n < propMapSmall:
		few := make([]propEntry, n+1, min(propMapSmall, max(4, 2*n)))
		copy(few, m.few)
		few[n] = propEntry{name, value}
		m.few = few
	default:
		m.many = make(map[unistring.String]Value, 2*propMapSmall)
		for _, e := range m.few {
			m.many[e.name] = e.value
		}
		m.many[name] = value
		m.few = nil
	}
}

func (m *propMap) remove(name unistring.String) {
	if m.many != nil {
		delete(m.many, name)
		return
	}
	for i := range m.few {
		if m.few[i].name == name {
			last := len(m.few) - 1
			copy(m.few[i:], m.few[i+1:])
			m.few[last] = propEntry{}
			m.few = m.few[:last]
			return
		}
	}
}
