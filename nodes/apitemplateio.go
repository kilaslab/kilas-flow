package nodes

import (
	"strings"

	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The APITemplate.io node renders an image or a PDF from a template kept in an
// APITemplate.io account, once per input item, and can download the file it
// produced into the item's binary data.
//
// Its parameters carry n8n's keys, values and defaults (n8n-nodes-base.
// apiTemplateIo, version 1), so an imported node reads them as written. It
// calls APITemplate.io's version 2 REST API, which replaced the version 1 API
// n8n's node was written against; the request bodies are the same.
const (
	APITemplateIoExecutorID = "core.apiTemplateIo"
	APITemplateIoNodeType   = "kilasflow.apiTemplateIo"
	// APITemplateIoCredentialType is n8n's own name for the credential.
	APITemplateIoCredentialType = "apiTemplateIoApi"
	// apiTemplateIoAPIRoot is the only address the node signs requests for.
	// No parameter supplies any part of it.
	apiTemplateIoAPIRoot = "https://rest.apitemplate.io/v2"
)

// The resources and the operation the node runs, with n8n's defaults.
const (
	APITemplateIoResourceImage   = "image"
	APITemplateIoResourcePDF     = "pdf"
	APITemplateIoOperationCreate = "create"
	APITemplateIoDefaultResource = APITemplateIoResourceImage
	// APITemplateIoDefaultBinaryProperty is n8n's default output field.
	APITemplateIoDefaultBinaryProperty = "data"
)

// APITemplateIoParameterKeys are the top-level parameters the node reads,
// n8n's names; the importer refuses any other.
var APITemplateIoParameterKeys = []string{
	"resource", "operation", "imageTemplateId", "pdfTemplateId", "jsonParameters", "download",
	"binaryProperty", "overridesJson", "propertiesJson", "overridesUi", "propertiesUi", "options",
}

func apiTemplateIoNode() node.Definition {
	on := func(key string, values ...any) node.Condition { return node.Condition{Key: key, Values: values} }
	show := func(conditions ...node.Condition) node.Visibility { return node.Visibility{Show: conditions} }
	keyValue := []node.PropertyDefinition{
		{Key: "key", Label: "Key", Kind: node.PropertyString, Default: "", Description: "The name of the property."},
		{Key: "value", Label: "Value", Kind: node.PropertyString, Default: "", Description: "The value to give it."},
	}
	return node.Definition{
		Type:        APITemplateIoNodeType,
		Version:     workflow.V(1),
		DisplayName: "APITemplate.io",
		Description: "Generates an image or a PDF from an APITemplate.io template.",
		Category:    "Core",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:stamp"},
		IconColor:   "#3a7bd5",
		Subtitle:    "{{ $parameter.operation }}: {{ $parameter.resource }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Credentials: []node.CredentialRequirement{{Type: APITemplateIoCredentialType, Required: true}},
		Parameters: []node.PropertyDefinition{
			{
				Key: "resource", Label: "Resource", Kind: node.PropertyOptions, Default: APITemplateIoDefaultResource,
				Options: []node.PropertyOption{
					{Label: "Image", Value: APITemplateIoResourceImage},
					{Label: "PDF", Value: APITemplateIoResourcePDF},
				},
			},
			{
				Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: APITemplateIoOperationCreate,
				Options: []node.PropertyOption{{Label: "Create", Value: APITemplateIoOperationCreate}},
			},
			{
				Key: "imageTemplateId", Label: "Template ID", Kind: node.PropertyString, Required: true, Default: "",
				Description:    "The ID of the image template, as Manage Templates in APITemplate.io shows it.",
				DisplayOptions: show(on("resource", APITemplateIoResourceImage)),
			},
			{
				Key: "pdfTemplateId", Label: "Template ID", Kind: node.PropertyString, Required: true, Default: "",
				Description:    "The ID of the PDF template, as Manage Templates in APITemplate.io shows it.",
				DisplayOptions: show(on("resource", APITemplateIoResourcePDF)),
			},
			{
				Key: "jsonParameters", Label: "JSON Parameters", Kind: node.PropertyBoolean, Default: false,
				Description: "Give the overrides or the properties as JSON instead of row by row.",
			},
			{
				Key: "download", Label: "Download", Kind: node.PropertyBoolean, Default: false,
				Description: "Download the file APITemplate.io produced into the item's binary data.",
			},
			{
				Key: "binaryProperty", Label: "Put Output File in Field", Kind: node.PropertyString, Required: true,
				Default:        APITemplateIoDefaultBinaryProperty,
				Description:    "The binary field the downloaded file goes in.",
				DisplayOptions: show(on("download", true)),
			},
			{
				Key: "overridesJson", Label: "Overrides (JSON)", Kind: node.PropertyJSON, Default: "",
				Description:    `The template's objects to change, as a list such as [{"name": "text_1", "text": "hello world"}].`,
				DisplayOptions: show(on("resource", APITemplateIoResourceImage), on("jsonParameters", true)),
			},
			{
				Key: "propertiesJson", Label: "Properties (JSON)", Kind: node.PropertyJSON, Default: "",
				Description:    `The data the PDF template renders, as an object such as {"name": "Ann"}.`,
				DisplayOptions: show(on("resource", APITemplateIoResourcePDF), on("jsonParameters", true)),
			},
			{
				Key: "overridesUi", Label: "Overrides", Kind: node.PropertyFixedCollection,
				Description: "One override per object of the template to change, each a set of properties such as name and text.",
				TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add override"},
				Groups: []node.PropertyGroup{{Key: "overrideValues", Label: "Override", Fields: []node.PropertyDefinition{{
					Key: "propertiesUi", Label: "Properties", Kind: node.PropertyFixedCollection,
					TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add property"},
					Groups:      []node.PropertyGroup{{Key: "propertyValues", Label: "Property", Fields: keyValue}},
				}}}},
				DisplayOptions: show(on("resource", APITemplateIoResourceImage), on("jsonParameters", false)),
			},
			{
				Key: "propertiesUi", Label: "Properties", Kind: node.PropertyFixedCollection,
				Description:    "The data the PDF template renders, one property per row.",
				TypeOptions:    &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add property"},
				Groups:         []node.PropertyGroup{{Key: "propertyValues", Label: "Property", Fields: keyValue}},
				DisplayOptions: show(on("resource", APITemplateIoResourcePDF), on("jsonParameters", false)),
			},
			{
				Key: "options", Label: "Options", Kind: node.PropertyCollection,
				Fields: []node.PropertyDefinition{{
					Key: "fileName", Label: "File Name", Kind: node.PropertyString, Default: "",
					Description: "The downloaded file's name, with its extension, such as report.pdf. Empty keeps the name APITemplate.io gave it.",
				}},
				DisplayOptions: show(on("download", true)),
			},
		},
		SharedSettings: sharedSettings(),
		ExecutorID:     APITemplateIoExecutorID,
		Validate:       validateAPITemplateIo,
	}
}

// validateAPITemplateIo refuses a literal resource or operation the node does
// not run. An expression is judged per item when the node runs.
func validateAPITemplateIo(n workflow.Node) error {
	resource, literal := n.Parameters["resource"].(string)
	if !literal || strings.HasPrefix(resource, "=") {
		return nil
	}
	if resource == "" {
		resource = APITemplateIoDefaultResource
	}
	operation, literalOperation := n.Parameters["operation"].(string)
	if !literalOperation || strings.HasPrefix(operation, "=") {
		return nil
	}
	if operation == "" {
		operation = APITemplateIoOperationCreate
	}
	return apiTemplateIoSupports(resource, operation)
}
