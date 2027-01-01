package n8n

// unwrapTemplate is the workflow inside a template download, or the payload as
// it was. n8n's template site and its API hand a workflow back inside a record
// of its own, and an export of one workflow is a list of one. The record's name
// is returned for a workflow that has none of its own. What holds several
// workflows, or none, is left for the importer to refuse.
func unwrapTemplate(payload []byte) (workflow []byte, name string) {
	found, err := SplitExport(payload, 1)
	if err != nil || len(found) != 1 {
		return payload, ""
	}
	if found[0].Named {
		name = found[0].Name
	}
	return found[0].Payload, name
}
