package main

import (
	"fmt"
	"slices"
)

// The workflows are written against the node types and versions 0.1.0 shipped:
// the documents are the old release's, and the new one has to run them as they
// were saved.

func node(id, nodeType string, parameters object) object {
	return object{
		"id": id, "name": id, "type": nodeType, "typeVersion": 1,
		"position": object{"x": 0, "y": 0}, "parameters": parameters,
	}
}

// expr is a parameter whose value is an expression, in the marker shape a
// document stores.
func expr(source string) object {
	return object{"mode": "expression", "value": "{{ " + source + " }}"}
}

func withCredential(from object, credentialType, id string) object {
	from["credentials"] = object{credentialType: id}
	return from
}

// chain builds a document whose nodes run one after another over "main".
func chain(name string, nodes ...object) object {
	connections := []any{}
	for index := 1; index < len(nodes); index++ {
		connections = append(connections, connect(text(nodes[index-1], "id"), "main", text(nodes[index], "id")))
	}
	return document(name, nodes, connections)
}

func document(name string, nodes []object, connections []any) object {
	for index, entry := range nodes {
		entry["position"] = object{"x": index * 220, "y": 0}
	}
	return object{"schemaVersion": 1, "name": name, "settings": object{}, "nodes": nodes, "connections": connections}
}

func connect(source, port, target string) object {
	return object{
		"id": fmt.Sprintf("%s-%s-%s", source, port, target), "kind": "main",
		"source": object{"nodeId": source, "port": port},
		"target": object{"nodeId": target, "port": "main"},
	}
}

func webhookNode(path, method, mode string) object {
	return node("hook", "kilasflow.webhook", object{
		"path": path, "httpMethod": method, "authentication": "none", "responseMode": mode,
	})
}

// endpointNode is an API Endpoint that answers with the workflow's last item.
// execution is its Execution option, "" where the author chose none.
func endpointNode(path, method, execution string) object {
	options := object{}
	if execution != "" {
		options["execution"] = execution
	}
	return node("hook", "kilasflow.apiEndpoint", object{
		"method": method, "version": "v1", "path": path, "authentication": "none", "responseMode": "lastNode", "options": options,
	})
}

func withParameter(from object, name string, value any) object {
	from["parameters"].(object)[name] = value
	return from
}

// tolerant is a node whose failure does not end the run.
func tolerant(from object) object {
	from["settings"] = object{"onError": "continueRegularOutput"}
	return from
}

func set(id string, assignments object) object {
	return node(id, "kilasflow.set", object{"assignments": assignments})
}

func javascript(id, code string) object {
	return node(id, "kilasflow.jsCode", object{"mode": "runOnceForAllItems", "jsCode": code})
}

// much makes forty items out of the key in the hook's body, with a text of size
// repetitions in each. A run with a third of a megabyte is stored in another
// form while it pauses than a small one.
func much(size int) object {
	return javascript("much", fmt.Sprintf(`const key = items[0].json.body.key;
		return Array.from({length: 40}, (_, n) => ({json: {key, n, text: (key + '-' + n + ';').repeat(%d)}}));`, size))
}

// stillMuch fails the run unless its items and the ones much made are there as
// they were. It changes its own, which nobody else may see, and hands on the
// first of them, or all. With hands 0 it looks only at the ones much made, and
// hands on what it got: a run that a call resumes goes on with the call.
func stillMuch(id string, size, hands int) object {
	if hands == 0 {
		return javascript(id, fmt.Sprintf(`const key = $('hook').first().json.body.key;
			const made = $('much').all();
			const wrong = made.findIndex((item, n) => item.json.key !== key || item.json.n !== n || item.json.text !== (key + '-' + n + ';').repeat(%d));
			if (made.length !== 40 || wrong >= 0) throw new Error('of ' + made.length + ' items the first that changed is ' + wrong);
			return items;`, size))
	}
	return javascript(id, fmt.Sprintf(`const key = $('hook').first().json.body.key;
		const made = $('much').all();
		for (const list of [items, made]) {
			const wrong = list.findIndex((item, n) => item.json.key !== key || item.json.n !== n || item.json.text !== (key + '-' + n + ';').repeat(%d));
			if (list.length !== 40 || wrong >= 0) throw new Error('of ' + list.length + ' items the first that changed is ' + wrong);
		}
		items.forEach(item => { item.json.%s = true; });
		if (made.concat($('much').all()).some(item => item.json.%s)) throw new Error('a step sees what another one changed');
		return items.slice(0, %d);`, size, id, id, hands))
}

// callStub posts to the stub's counter under the run's own key, which is how a
// scenario learns whether a run's effect happened, and how often. key is an
// expression.
func callStub(id string, stub *Stub, name, key string, ms int) object {
	return node(id, "kilasflow.httpRequest", object{
		"method": "POST", "url": expr(fmt.Sprintf("'%s?name=%s&ms=%d&key=' + %s", stub.URL("/call"), name, ms, key)),
		"requestTimeoutSeconds": 60,
	})
}

func locator(id string) object { return object{"__rl": true, "mode": "id", "value": id} }

// findRows reads the rows whose column equals value, and always hands on an
// item, so that the workflow answers when there are none.
func findRows(id, datastore, column string, value any, limit int) object {
	found := node(id, "kilasflow.datastore", object{
		"resource": "row", "operation": "get", "dataTableId": locator(datastore), "limitPerInputRow": limit,
		"filters": object{"conditions": []object{{"keyName": column, "condition": "eq", "keyValue": value}}},
	})
	found["settings"] = object{"alwaysOutputData": true}
	return found
}

func insertRow(id, datastore string, values object) object {
	return node(id, "kilasflow.datastore", object{
		"resource": "row", "operation": "insert", "dataTableId": locator(datastore),
		"columns": object{"mappingMode": "defineBelow", "value": values, "matchingColumns": []any{}, "schema": []any{}},
	})
}

// meet has the two ways out of an IF come together again: a Merge that waits
// for both, with more steps on each than one, whatever the condition says.
// begin are the steps up to the IF and end those after the Merge.
func meet(name string, begin []object, condition string, end ...object) object {
	branch := node("branch", "kilasflow.if", object{"conditions": object{
		"combinator": "and", "options": object{"caseSensitive": true, "typeValidation": "strict"},
		"conditions": []any{object{"leftValue": expr(condition), "rightValue": 1, "operator": object{"type": "number", "operation": "equals"}}},
	}})
	nodes := append(slices.Clone(begin), branch)
	merge := node("merge", "kilasflow.merge", object{"mode": "append"})
	ways := []object{set("yes1", object{"way": "yes"}), set("yes2", object{"steps": 2}), set("no1", object{"way": "no"}), set("no2", object{"steps": 2}), set("no3", object{"steps": 3})}
	straight := func(steps []object) []any { return chain("", steps...)["connections"].([]any) }
	connections := straight(nodes)
	connections = append(connections, connect("branch", "true", "yes1"), connect("branch", "false", "no1"),
		wire("main", "yes2", "main", "merge"), wire("main", "no3", "main", "merge"))
	connections[len(connections)-2].(object)["target"].(object)["port"] = "input1"
	connections[len(connections)-1].(object)["target"].(object)["port"] = "input2"
	connections = slices.Concat(connections, straight(ways[:2]), straight(ways[2:]), straight(append([]object{merge}, end...)))
	return document(name, slices.Concat(nodes, ways, []object{merge}, end), connections)
}

// rounds runs three batches of one item through a loop whose body parts and
// meets again, another way in each batch, and fails unless the loop then hands
// over exactly the three. step is the first of the body, pause what is waited
// for in it, and end what comes after the loop.
func rounds(name string, hook, step object, pause []object, end ...object) object {
	body := meet(name, []object{step}, "$('loop').item.json.i % 2", append(slices.Clone(pause), set("back", object{"i": expr("$('loop').item.json.i")}))...)
	head := chain("", hook, javascript("make", `return [0, 1, 2].map(i => ({json: {i, key: items[0].json.body.key}}));`), node("loop", "kilasflow.loop", object{"batchSize": 1}))
	tail := chain("", append([]object{javascript("check", `
		const seen = items.map(item => item.json.i).sort().join();
		if (seen !== '0,1,2') throw new Error('the loop handed over ' + seen);
		return [{json: {batches: items.length}}];`)}, end...)...)
	nodes := slices.Concat(head["nodes"].([]object), body["nodes"].([]object), tail["nodes"].([]object))
	return document(name, nodes, slices.Concat(head["connections"].([]any), body["connections"].([]any), tail["connections"].([]any), []any{
		connect("loop", "loop", text(step, "id")), connect("back", "main", "loop"), connect("loop", "done", "check"),
	}))
}
