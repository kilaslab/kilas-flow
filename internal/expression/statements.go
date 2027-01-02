package expression

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"unicode/utf8"
)

// This file runs what syntax.go reads.

// evalPart runs the nodes that few expressions have. evalNode asks here last.
func (e *evaluator) evalPart(expression node) (any, error) {
	switch typed := expression.(type) {
	case listPartsNode:
		return e.listParts(typed)
	case objectPartsNode:
		return e.objectParts(typed)
	case typeofNode:
		return e.typeOf(typed.operand)
	case localNode:
		return e.eval(typed.name)
	case patternNode:
		return typed.pattern, nil
	case newPatternNode:
		return e.newPattern(typed)
	case newDateNode:
		args, err := e.arguments(callNode{args: typed.args})
		if err != nil {
			return nil, err
		}
		return e.newDate(args)
	case setNode:
		return e.setOf(typed.values)
	case arrayOfNode:
		return e.arrayOf(typed.length)
	case apartNode:
		return e.apart(typed)
	case *blockNode:
		value, returned, err := e.block(typed)
		if err == nil && !returned {
			value = Undefined
		}
		return value, err
	case spreadNode:
		return nil, fmt.Errorf("... is only meaningful inside a function call")
	}
	return nil, fmt.Errorf("expression node %T is not supported", expression)
}

// spread is the entries that `...value` puts into a list or a call.
func (e *evaluator) spread(value any) ([]any, error) {
	switch typed := value.(type) {
	case []any:
		if err := e.charge(len(typed) / entryRate); err != nil {
			return nil, err
		}
		return typed, e.holdList(len(typed))
	case string:
		text, err := e.valid(typed)
		if err != nil {
			return nil, err
		}
		return e.characters(text, math.MaxInt)
	}
	return nil, fmt.Errorf("... needs a list to expand")
}

func (e *evaluator) listParts(list listPartsNode) (any, error) {
	if err := e.holdList(len(list.elements)); err != nil {
		return nil, err
	}
	values := make([]any, 0, len(list.elements))
	for _, element := range list.elements {
		spread, spreads := element.(spreadNode)
		if spreads {
			element = spread.value
		}
		value, err := e.eval(element)
		if err != nil {
			return nil, err
		}
		if !spreads {
			values = append(values, value)
			continue
		}
		entries, err := e.spread(value)
		if err != nil {
			return nil, err
		}
		values = append(values, entries...)
	}
	return values, nil
}

func (e *evaluator) objectParts(object objectPartsNode) (any, error) {
	if err := e.holdFields(len(object.parts)); err != nil {
		return nil, err
	}
	made := make(map[string]any, len(object.parts))
	for _, part := range object.parts {
		key := part.key
		if part.computed != nil {
			name, err := e.eval(part.computed)
			if err != nil {
				return nil, err
			}
			if isObjectValue(name) {
				return nil, fmt.Errorf("an object needs a text or a number for the name of a field, not %s", brief(name))
			}
			if key, err = e.argument(name); err != nil {
				return nil, err
			}
			if err := e.scan(len(key), copyRate); err != nil {
				return nil, err
			}
		}
		value, err := e.eval(part.value)
		if err != nil {
			return nil, err
		}
		if !part.spread {
			made[key] = value
			continue
		}
		if err := e.copyFields(made, value); err != nil {
			return nil, err
		}
	}
	return made, nil
}

// copyFields is what `{...value}` and Object.assign put into an object.
func (e *evaluator) copyFields(into map[string]any, value any) error {
	switch typed := value.(type) {
	case nil, undefinedValue, bool, float64, int, int64, closure, *jsDate, *pattern:
		// None of these has a field of its own.
		return nil
	case string:
		text, err := e.valid(typed)
		if err != nil {
			return err
		}
		if strings.ContainsFunc(text, func(char rune) bool { return char > math.MaxUint16 }) {
			return errHalfCharacter
		}
		if value, err = e.characters(text, math.MaxInt); err != nil {
			return err
		}
	case []any:
	case map[string]any:
		fields := members(typed)
		names := 0
		for name := range fields {
			names += len(name)
		}
		if err := e.charge(len(fields)/2 + names/copyRate); err != nil {
			return err
		}
		if err := e.hold(times(len(fields), fieldSize)); err != nil {
			return err
		}
		for name, entry := range fields {
			into[name] = entry
		}
		return nil
	default:
		return fmt.Errorf("... needs an object to expand, not %s", brief(value))
	}
	keys, at, err := e.fieldsOf(value, "...")
	if err != nil {
		return err
	}
	if err := e.hold(times(len(keys), fieldSize)); err != nil {
		return err
	}
	for index, key := range keys {
		into[key] = at(index)
	}
	return nil
}

func (e *evaluator) typeOf(operand node) (any, error) {
	if name, ok := operand.(identNode); ok && !e.isBound(name.name) {
		if _, isFunction := builtins[name.name]; isFunction && globals[name.name] == nil {
			return "function", nil
		}
		value, err := e.identifier(name.name)
		var unknown unknownNameError
		if errors.As(err, &unknown) && !strings.HasPrefix(name.name, "$") {
			return "undefined", nil
		}
		if err != nil {
			return nil, err
		}
		return typeName(value), nil
	}
	value, err := e.eval(operand)
	if err != nil {
		return nil, err
	}
	if member, ok := operand.(memberNode); ok && IsUndefined(value) {
		// Reading a method without calling it gives nothing here, and a function
		// in JavaScript.
		if _, isMethod := methods[member.name]; isMethod && !e.isField(member) {
			return nil, fmt.Errorf("typeof cannot tell whether there is a function %s(); ask for the type of the value", member.name)
		}
	}
	return typeName(value), nil
}

// isField is whether a name can only be a field of what it is read of: an object
// has none of the methods here but these, and `typeof $json.first` asks for a
// field.
func (e *evaluator) isField(member memberNode) bool {
	switch member.name {
	case "toString", "toLocaleString", "valueOf", "hasOwnProperty":
		return false
	}
	owner, err := e.eval(member.object)
	if err != nil {
		return false
	}
	_, isNode := nodeReadOf(owner)
	_, isObject := owner.(map[string]any)
	return isObject && !isNode
}

func typeName(value any) string {
	switch typed := value.(type) {
	case undefinedValue:
		return "undefined"
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, int, int64:
		return "number"
	case closure:
		return "function"
	case namespaceValue:
		if typed.tag() == "Object" {
			return "function"
		}
	}
	return "object"
}

// setOf is the entries of `new Set(values)`: the first of those that are the
// same, which two lists or objects are when they are one.
func (e *evaluator) setOf(values node) (any, error) {
	value, err := e.eval(values)
	if err != nil || isNullish(value) {
		return []any{}, err
	}
	list, err := e.spread(value)
	if err != nil {
		return nil, err
	}
	if err := e.hold(times(len(list), fieldSize)); err != nil {
		return nil, err
	}
	type place struct {
		at    uintptr
		count int
	}
	seen := make(map[place]bool)
	kept := make([]any, 0, len(list))
	for _, entry := range list {
		switch entry.(type) {
		case []any, map[string]any, *jsDate, *pattern:
			held := reflect.ValueOf(entry)
			at := place{at: held.Pointer()}
			if held.Kind() == reflect.Slice {
				at.count = held.Len()
			}
			if seen[at] && at.at != 0 && (held.Kind() != reflect.Slice || at.count > 0) {
				continue
			}
			seen[at] = true
		default:
			if isObjectValue(entry) {
				return nil, fmt.Errorf("new Set() cannot tell whether two dates or functions are one; use a text or a number of each")
			}
		}
		kept = append(kept, entry)
	}
	return removeDuplicates(e, kept, nil)
}

func (e *evaluator) arrayOf(length node) (any, error) {
	value, err := e.eval(length)
	if err != nil {
		return nil, err
	}
	number, ok := numberValue(value)
	if !ok {
		return []any{value}, e.holdList(1)
	}
	if number < 0 || number != math.Trunc(number) || number >= 1<<32 {
		return nil, fmt.Errorf("Array() needs a whole number of entries")
	}
	if err := e.charge(int(number) / entryRate); err != nil {
		return nil, err
	}
	if err := e.holdList(int(number)); err != nil {
		return nil, err
	}
	list := make([]any, int(number))
	for index := range list {
		list[index] = Undefined
	}
	return list, nil
}

// notYet is what a constant holds before its statement ran.
var notYet = lineageError{reason: "expression reads a constant before it has a value"}

// inScope runs something with more names than there were.
func (e *evaluator) inScope(names []string, run func(here *scope) error) error {
	if err := e.hold(collectionSize + times(len(names), entrySize)); err != nil {
		return err
	}
	saved := e.vars
	here := &scope{parent: saved, params: names, args: make([]any, len(names))}
	for index := range here.args {
		here.args[index] = notYet
	}
	e.vars = here
	err := run(here)
	e.vars = saved
	return err
}

func (e *evaluator) apart(body apartNode) (value any, err error) {
	args := e.vars
	err = e.inScope(body.names, func(here *scope) error {
		if e.ctx.tracer != nil {
			here.origins = args.origins
		}
		for index, pattern := range body.patterns {
			if pattern == nil {
				continue
			}
			var arg any = Undefined
			if index < len(args.args) {
				arg = args.args[index]
			}
			if err := e.bind(pattern, arg, here); err != nil {
				return err
			}
		}
		value, err = e.eval(body.body)
		return err
	})
	return value, err
}

// bind gives the names of a binding their values.
func (e *evaluator) bind(to *binding, value any, here *scope) error {
	if err := e.charge(1 + len(here.params)/16); err != nil {
		return err
	}
	var err error
	if IsUndefined(value) && to.fallback != nil {
		if value, err = e.eval(to.fallback); err != nil {
			return err
		}
	}
	switch {
	case to.name != "":
		for index, name := range here.params {
			if name == to.name {
				here.args[index] = value
			}
		}
		return nil
	case isNullish(value):
		return fmt.Errorf("expression cannot take %s apart", describeValue(value))
	case to.object:
		return e.bindFields(to, value, here)
	}
	list, ok := value.([]any)
	if !ok {
		if _, isText := value.(string); !isText {
			return fmt.Errorf("expression cannot take %s apart as a list", describeValue(value))
		}
		if list, err = e.spread(value); err != nil {
			return err
		}
	}
	for index, entry := range to.entries {
		if entry == nil {
			continue
		}
		var part any = Undefined
		if index < len(list) {
			part = list[index]
		}
		if err := e.bind(entry, part, here); err != nil {
			return err
		}
	}
	if to.rest == nil {
		return nil
	}
	left, err := e.spread(list[min(len(to.entries), len(list)):])
	if err != nil {
		return err
	}
	return e.bind(to.rest, append([]any{}, left...), here)
}

func (e *evaluator) bindFields(to *binding, value any, here *scope) error {
	for _, field := range to.fields {
		var part any
		var err error
		switch typed := value.(type) {
		case string:
			if field.key == "length" {
				part, err = e.length(typed)
				break
			}
			part = Undefined
			if at, ok := indexOf(field.key); ok && at >= 0 {
				if utf8.RuneCountInString(typed) > at {
					part, _, err = e.charAt(typed, at)
				}
			}
		case inputSource:
			if part, err = typed.member(field.key); err == nil {
				err = e.holdView(part)
			}
		case []any:
			found := false
			if part, found, err = e.matchField(typed, field.key); !found {
				part, err = readIndex(value, field.key)
			}
		default:
			part, err = readMember(value, field.key)
		}
		if err != nil {
			return err
		}
		if refusal, unavailable := part.(lineageError); unavailable {
			return errors.New(refusal.reason)
		}
		if err := e.bind(field.to, part, here); err != nil {
			return err
		}
	}
	if to.rest == nil {
		return nil
	}
	rest := map[string]any{}
	if err := e.copyFields(rest, value); err != nil {
		return err
	}
	for _, field := range to.fields {
		delete(rest, field.key)
	}
	return e.bind(to.rest, rest, here)
}

// block runs statements until one returns.
func (e *evaluator) block(block *blockNode) (value any, returned bool, err error) {
	// It takes stack as a node does (see maxCallDepth).
	e.depth++
	defer func() { e.depth-- }()
	err = e.inScope(block.names, func(here *scope) error {
		for _, statement := range block.statements {
			if value, returned, err = e.statement(statement, here); err != nil || returned {
				return err
			}
		}
		return nil
	})
	return value, returned, err
}

func (e *evaluator) statement(statement node, here *scope) (value any, returned bool, err error) {
	if err := e.charge(1); err != nil {
		return nil, false, err
	}
	switch typed := statement.(type) {
	case declareNode:
		if value, err = e.eval(typed.value); err != nil {
			return nil, false, err
		}
		if e.ctx.tracer != nil {
			e.ctx.tracer.note(here, typed.to.names(nil))
		}
		return nil, false, e.bind(typed.to, value, here)
	case returnNode:
		value, err = e.eval(typed.value)
		return value, true, err
	case ifNode:
		test, err := e.eval(typed.test)
		if err != nil {
			return nil, false, err
		}
		branch := typed.otherwise
		if truthy(test) {
			branch = typed.then
		}
		if branch == nil {
			return nil, false, nil
		}
		e.depth++
		defer func() { e.depth-- }()
		return e.statement(branch, here)
	case changeNode:
		_, err = e.eval(typed.call)
		return nil, false, err
	case *blockNode:
		return e.block(typed)
	}
	return nil, false, fmt.Errorf("expression node %T is not supported", statement)
}
