package main

import "fmt"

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
