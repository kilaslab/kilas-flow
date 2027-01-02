package nodes

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"path"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/f64"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/tiff"
	_ "golang.org/x/image/webp" // reads WebP; the module has no WebP writer

	"github.com/kilaslab/kilas-flow/internal/engine"
	"github.com/kilaslab/kilas-flow/internal/expression"
	"github.com/kilaslab/kilas-flow/internal/node"
	"github.com/kilaslab/kilas-flow/internal/workflow"
)

// The Edit Image node's server-owned binding and type.
const (
	EditImageExecutorID = "core.editImage"
	EditImageNodeType   = "kilasflow.editImage"
)

// The Edit Image node's operations, as n8n names them.
const (
	EditImageBlur        = "blur"
	EditImageBorder      = "border"
	EditImageComposite   = "composite"
	EditImageCreate      = "create"
	EditImageCrop        = "crop"
	EditImageDraw        = "draw"
	EditImageInformation = "information"
	EditImageMultiStep   = "multiStep"
	EditImageResize      = "resize"
	EditImageRotate      = "rotate"
	EditImageText        = "text"
)

// EditImageOperations are the operations the node runs. n8n's node also has
// shear and transparent; those are refused by name, here and by the importer.
var EditImageOperations = []string{
	EditImageBlur, EditImageBorder, EditImageComposite, EditImageCreate, EditImageCrop, EditImageDraw,
	EditImageInformation, EditImageMultiStep, EditImageResize, EditImageRotate, EditImageText,
}

// editImageStepOperations are the operations one step of a multi-step edit may
// be: every one that changes the picture.
var editImageStepOperations = []string{
	EditImageBlur, EditImageBorder, EditImageComposite, EditImageCreate, EditImageCrop, EditImageDraw,
	EditImageResize, EditImageRotate, EditImageText,
}

// EditImageOptionKeys are the options the node implements.
var EditImageOptionKeys = []string{"fileName", "format", "quality"}

// editImageWriteFormats are the formats the node writes, as n8n names them.
// WebP is read and not written.
var editImageWriteFormats = []string{"bmp", "gif", "jpeg", "png", "tiff"}

// The resize choices, as n8n names them.
const (
	editImageResizeIgnoreAspect = "ignoreAspectRatio"
	editImageResizeMaximumArea  = "maximumArea"
	editImageResizeMinimumArea  = "minimumArea"
	editImageResizeOnlyLarger   = "onlyIfLarger"
	editImageResizeOnlySmaller  = "onlyIfSmaller"
	editImageResizePercent      = "percent"
)

// The limits that keep a hostile picture from filling the engine's memory. A
// decoded picture costs four bytes a pixel whatever its file size, so the
// pixel count is checked from the file's header before anything is decoded,
// and again for every canvas an operation would make.
const (
	editImageMaxInput      = 32 << 20
	editImageMaxPixels     = 40_000_000
	editImageMaxBlurRadius = 1000
	editImageMaxFontSize   = 2000
)

func editImageNode() node.Definition {
	fields := editImageOperationFields()
	stepFields := append([]node.PropertyDefinition{{
		Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Default: EditImageBorder,
		Options: editImageOperationOptions(editImageStepOperations),
	}}, fields...)
	parameters := []node.PropertyDefinition{
		{
			Key: "operation", Label: "Operation", Kind: node.PropertyOptions, Required: true, Default: EditImageBorder,
			Options:     editImageOperationOptions(EditImageOperations),
			Description: "What to do to the picture. Multi step runs several operations in order on one picture.",
		},
		{
			Key: "dataPropertyName", Label: "Property name", Kind: node.PropertyString, Default: "data",
			Description: "The binary field that holds the picture, and the field the result is written to.",
		},
		{
			Key: "operations", Label: "Operations", Kind: node.PropertyFixedCollection,
			VisibleWhen: []node.VisibilityCondition{{Key: "operation", Equals: EditImageMultiStep}},
			TypeOptions: &node.TypeOptions{MultipleValues: true, MultipleValueButtonText: "Add operation"},
			Description: "The operations to run, top to bottom.",
			Groups:      []node.PropertyGroup{{Key: "operations", Label: "Operations", Fields: stepFields}},
		},
	}
	parameters = append(parameters, fields...)
	parameters = append(parameters, node.PropertyDefinition{
		Key: "options", Label: "Options", Kind: node.PropertyCollection,
		Fields: []node.PropertyDefinition{
			{Key: "fileName", Label: "File name", Kind: node.PropertyString,
				Description: "The result's file name. Empty keeps the picture's own name."},
			{Key: "format", Label: "Format", Kind: node.PropertyOptions,
				Options: []node.PropertyOption{
					{Label: "BMP", Value: "bmp"}, {Label: "GIF", Value: "gif"}, {Label: "JPEG", Value: "jpeg"},
					{Label: "PNG", Value: "png"}, {Label: "TIFF", Value: "tiff"},
				},
				Description: "The format the result is written in. Empty keeps the picture's own format. A WebP picture needs a format chosen, because WebP is read and not written."},
			{Key: "quality", Label: "Quality", Kind: node.PropertyNumber,
				Description: "JPEG quality from 0 to 100. Empty writes 75. The other formats are written without loss."},
		},
	})
	return node.Definition{
		Type:        EditImageNodeType,
		Version:     workflow.V(1),
		DisplayName: "Edit Image",
		Description: "Resizes, crops, rotates, blurs or borders a picture, writes text on it, layers pictures, makes a blank one, or reads a picture's size. Reads PNG, JPEG, GIF, BMP, TIFF and WebP; writes all but WebP.",
		Category:    "Transform",
		Group:       []node.NodeGroup{node.GroupTransform},
		Icon:        &node.NodeIcon{Light: "builtin:image"},
		IconColor:   "#7c3aed",
		Subtitle:    "{{ $parameter.operation }}",
		Inputs:      mainInput(),
		Outputs:     mainOutput(),
		Parameters:  parameters,

		SharedSettings: sharedSettings(),
		ExecutorID:     EditImageExecutorID,
		Validate:       validateEditImageConfiguration,
	}
}

var editImageOperationLabels = map[string]string{
	EditImageBlur: "Blur", EditImageBorder: "Border", EditImageComposite: "Composite", EditImageCreate: "Create",
	EditImageCrop: "Crop", EditImageDraw: "Draw", EditImageInformation: "Get information", EditImageMultiStep: "Multi step",
	EditImageResize: "Resize", EditImageRotate: "Rotate", EditImageText: "Text",
}

func editImageOperationOptions(operations []string) []node.PropertyOption {
	options := make([]node.PropertyOption, 0, len(operations))
	for _, operation := range operations {
		options = append(options, node.PropertyOption{Label: editImageOperationLabels[operation], Value: operation})
	}
	return options
}

// editImageOperationFields are the fields the operations read, shared by the
// node itself and by each step of a multi-step edit. Three names serve several
// operations with a different default for each, which one declared default
// cannot say, so those carry none and name their defaults in the description.
func editImageOperationFields() []node.PropertyDefinition {
	when := func(operations ...string) []node.VisibilityCondition {
		conditions := make([]node.VisibilityCondition, 0, len(operations))
		for _, operation := range operations {
			conditions = append(conditions, node.VisibilityCondition{Key: "operation", Equals: operation})
		}
		return conditions
	}
	const colourHelp = " A hex colour: #rrggbb, or #rrggbbtt where tt is how transparent it is, from 00 (solid) to ff (invisible)."
	return []node.PropertyDefinition{
		{Key: "blur", Label: "Blur", Kind: node.PropertyNumber, Default: float64(5), VisibleWhen: when(EditImageBlur),
			Description: "How many pixels the blur reaches, from 0 to 1000. 0 picks the reach from sigma."},
		{Key: "sigma", Label: "Sigma", Kind: node.PropertyNumber, Default: float64(2), VisibleWhen: when(EditImageBlur),
			Description: "How strong the blur is."},
		{Key: "borderWidth", Label: "Border width", Kind: node.PropertyNumber, Default: float64(10), VisibleWhen: when(EditImageBorder),
			Description: "The width, in pixels, of the border on the left and on the right."},
		{Key: "borderHeight", Label: "Border height", Kind: node.PropertyNumber, Default: float64(10), VisibleWhen: when(EditImageBorder),
			Description: "The height, in pixels, of the border on the top and on the bottom."},
		{Key: "borderColor", Label: "Border color", Kind: node.PropertyString, Default: "#000000", VisibleWhen: when(EditImageBorder),
			Description: "The border's colour." + colourHelp},
		{Key: "dataPropertyNameComposite", Label: "Composite image property", Kind: node.PropertyString, VisibleWhen: when(EditImageComposite),
			Description: "The binary field that holds the picture to lay over this one."},
		{Key: "operator", Label: "Operator", Kind: node.PropertyOptions, Default: "Over", VisibleWhen: when(EditImageComposite),
			Options:     []node.PropertyOption{{Label: "Over", Value: "Over"}},
			Description: "How the two pictures combine. Over lays the second on top of the first."},
		{Key: "backgroundColor", Label: "Background color", Kind: node.PropertyString, VisibleWhen: when(EditImageCreate, EditImageRotate),
			Description: "Create: the new picture's colour, solid white (#ffffff00) when empty. Rotate: the colour of the corners a turn uncovers, transparent (#ffffffff) when empty." + colourHelp},
		{Key: "width", Label: "Width", Kind: node.PropertyNumber, VisibleWhen: when(EditImageCreate, EditImageCrop, EditImageResize),
			Description: "The width in pixels, or in percent when the resize option is Percent. Empty is 50 for Create and 500 for Crop and Resize."},
		{Key: "height", Label: "Height", Kind: node.PropertyNumber, VisibleWhen: when(EditImageCreate, EditImageCrop, EditImageResize),
			Description: "The height in pixels, or in percent when the resize option is Percent. Empty is 50 for Create and 500 for Crop and Resize."},
		{Key: "resizeOption", Label: "Option", Kind: node.PropertyOptions, Default: editImageResizeMaximumArea, VisibleWhen: when(EditImageResize),
			Options: []node.PropertyOption{
				{Label: "Ignore aspect ratio", Value: editImageResizeIgnoreAspect},
				{Label: "Maximum area", Value: editImageResizeMaximumArea},
				{Label: "Minimum area", Value: editImageResizeMinimumArea},
				{Label: "Only if larger", Value: editImageResizeOnlyLarger},
				{Label: "Only if smaller", Value: editImageResizeOnlySmaller},
				{Label: "Percent", Value: editImageResizePercent},
			},
			Description: "Maximum area fits the picture inside the width and height and keeps its shape. Minimum area covers them and keeps its shape. Ignore aspect ratio stretches to exactly that size. Only if larger and Only if smaller fit the picture inside only when it is larger, or smaller, than the size given. Percent reads the width and height as percentages."},
		{Key: "positionX", Label: "Position X", Kind: node.PropertyNumber, VisibleWhen: when(EditImageComposite, EditImageCrop, EditImageText),
			Description: "Pixels from the left edge: where the crop starts, where the second picture goes, or where the text starts. Empty is 50 for Text and 0 otherwise."},
		{Key: "positionY", Label: "Position Y", Kind: node.PropertyNumber, VisibleWhen: when(EditImageComposite, EditImageCrop, EditImageText),
			Description: "Pixels from the top edge: where the crop starts, where the second picture goes, or the baseline of the first line of text. Empty is 50 for Text and 0 otherwise."},
		{Key: "rotate", Label: "Rotate", Kind: node.PropertyNumber, Default: float64(0), VisibleWhen: when(EditImageRotate),
			Description: "Degrees to turn the picture clockwise. A negative number turns it the other way."},
		{Key: "text", Label: "Text", Kind: node.PropertyString, TypeOptions: &node.TypeOptions{Rows: 2}, VisibleWhen: when(EditImageText),
			Description: "The text to write. It is drawn in the Go Regular typeface, which covers Latin, Greek and Cyrillic."},
		{Key: "fontSize", Label: "Font size", Kind: node.PropertyNumber, Default: float64(18), VisibleWhen: when(EditImageText),
			Description: "The text's size in pixels."},
		{Key: "fontColor", Label: "Font color", Kind: node.PropertyString, Default: "#000000", VisibleWhen: when(EditImageText),
			Description: "The text's colour." + colourHelp},
		{Key: "primitive", Label: "Primitive", Kind: node.PropertyOptions, Default: editImagePrimitiveRectangle, VisibleWhen: when(EditImageDraw),
			Options: []node.PropertyOption{
				{Label: "Circle", Value: editImagePrimitiveCircle},
				{Label: "Line", Value: editImagePrimitiveLine},
				{Label: "Rectangle", Value: editImagePrimitiveRectangle},
			},
			Description: "The shape to draw. A circle is filled around the start position, out to the end position. A line is one pixel wide, from the start to the end. A rectangle is filled between the start and the end as opposite corners."},
		{Key: "color", Label: "Color", Kind: node.PropertyString, Default: "#ff000000", VisibleWhen: when(EditImageDraw),
			Description: "The shape's colour." + colourHelp},
		{Key: "startPositionX", Label: "Start position X", Kind: node.PropertyNumber, Default: float64(50), VisibleWhen: when(EditImageDraw),
			Description: "Pixels from the left edge where the shape starts: a circle's centre, a line's first end, a rectangle's corner."},
		{Key: "startPositionY", Label: "Start position Y", Kind: node.PropertyNumber, Default: float64(50), VisibleWhen: when(EditImageDraw),
			Description: "Pixels from the top edge where the shape starts."},
		{Key: "endPositionX", Label: "End position X", Kind: node.PropertyNumber, Default: float64(250), VisibleWhen: when(EditImageDraw),
			Description: "Pixels from the left edge where the shape ends: a point on a circle's edge, a line's other end, a rectangle's opposite corner."},
		{Key: "endPositionY", Label: "End position Y", Kind: node.PropertyNumber, Default: float64(250), VisibleWhen: when(EditImageDraw),
			Description: "Pixels from the top edge where the shape ends."},
		{Key: "cornerRadius", Label: "Corner radius", Kind: node.PropertyNumber, Default: float64(0), VisibleWhen: when(EditImageDraw),
			Description: "Rectangle only: how far, in pixels, its corners round. 0 keeps them square; a radius past half the shorter side rounds that side fully."},
		{Key: "lineLength", Label: "Max line length", Kind: node.PropertyNumber, Default: float64(80), VisibleWhen: when(EditImageText),
			Description: "The most characters a line may hold before the text breaks onto the next line, at a space."},
	}
}

// editImageUnsupported is the error for an operation the node does not run. It
// names the operation, so a node never passes a picture through untouched.
func editImageUnsupported(operation string) error {
	return fmt.Errorf("the %q operation is not supported: Edit Image runs %s", operation, joinWithAnd(EditImageOperations))
}

func joinWithAnd(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func validateEditImageConfiguration(n workflow.Node) error {
	known := map[string]bool{}
	for _, key := range EditImageOptionKeys {
		known[key] = true
	}
	options, _ := n.Parameters["options"].(map[string]any)
	for key := range options {
		if !known[key] {
			return fmt.Errorf("option %q is not supported", key)
		}
	}
	if format, isText := options["format"].(string); isText && format != "" {
		if err := checkImageWriteFormat(format); err != nil {
			return err
		}
	}
	if expression.IsExpression(n.Parameters["operation"]) {
		return nil
	}
	operation := textValue(n.Parameters["operation"], EditImageBorder)
	if !containsString(EditImageOperations, operation) {
		return editImageUnsupported(operation)
	}
	if operation != EditImageMultiStep {
		return validateEditImageStep(operation, n.Parameters)
	}
	steps, err := editImageSteps(n.Parameters["operations"])
	if err != nil {
		return err
	}
	for index, step := range steps {
		if expression.IsExpression(step["operation"]) {
			continue
		}
		stepOperation := textValue(step["operation"], EditImageBorder)
		if !containsString(editImageStepOperations, stepOperation) {
			return fmt.Errorf("step %d: %w", index+1, editImageStepUnsupported(stepOperation))
		}
		if err := validateEditImageStep(stepOperation, step); err != nil {
			return fmt.Errorf("step %d: %w", index+1, err)
		}
	}
	return nil
}

func editImageStepUnsupported(operation string) error {
	if operation == EditImageInformation || operation == EditImageMultiStep {
		return fmt.Errorf("the %q operation cannot be a step of a multi-step edit: a step is %s", operation, joinWithAnd(editImageStepOperations))
	}
	return editImageUnsupported(operation)
}

// validateEditImageStep checks the choices that are fixed lists. Numbers and
// colours are checked when the node runs, because an expression may fill them.
func validateEditImageStep(operation string, step map[string]any) error {
	switch operation {
	case EditImageComposite:
		if operator, isText := step["operator"].(string); isText && operator != "" && operator != "Over" {
			return fmt.Errorf("the composite operator %q is not supported: Edit Image composites with Over", operator)
		}
	case EditImageDraw:
		if primitive, isText := step["primitive"].(string); isText && primitive != "" && !expression.IsExpression(primitive) {
			if err := checkImagePrimitive(primitive); err != nil {
				return err
			}
		}
	case EditImageResize:
		if option, isText := step["resizeOption"].(string); isText && option != "" {
			if _, err := resizeTarget(1, 1, 1, 1, option); err != nil {
				return err
			}
		}
	}
	return nil
}

func containsString(list []string, wanted string) bool {
	for _, candidate := range list {
		if candidate == wanted {
			return true
		}
	}
	return false
}

func checkImageWriteFormat(format string) error {
	if format == "webp" {
		return fmt.Errorf("the format webp is not supported: Edit Image reads WebP and writes %s", joinWithAnd(editImageWriteFormats))
	}
	if !containsString(editImageWriteFormats, format) {
		return fmt.Errorf("the format %q is not supported: Edit Image writes %s", format, joinWithAnd(editImageWriteFormats))
	}
	return nil
}

// editImageSteps reads a multi-step edit's rows.
func editImageSteps(value any) ([]map[string]any, error) {
	if value == nil {
		return nil, nil
	}
	collection, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("operations must be a fixed collection of steps")
	}
	list, _ := collection["operations"].([]any)
	steps := make([]map[string]any, 0, len(list))
	for index, entry := range list {
		step, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("step %d is not an object", index+1)
		}
		steps = append(steps, step)
	}
	return steps, nil
}

func executeEditImage(ctx context.Context, ir workflow.IRNode, input workflow.NodeInput, request engine.Request) (workflow.NodeOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	items := input["main"]
	if len(items) == 0 {
		return workflow.NodeOutput{[]workflow.Item{}}, nil
	}
	if request.Binaries == nil {
		return nil, fmt.Errorf("node %q: binary storage is not configured on this install", ir.Name)
	}
	out := make([]workflow.Item, 0, len(items))
	memory := &stepMemory{ctx: ctx}
	for index, item := range items {
		parameters, err := expression.Resolve(ir.Parameters, expressionContext(item, input, request, index))
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		var built workflow.Item
		err = memory.holding(func() (err error) {
			built, err = editImageItem(ctx, memory, parameters, item, request.Binaries)
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("node %q: item %d: %w", ir.Name, request.ItemOffset+index+1, err)
		}
		out = append(out, built)
	}
	return workflow.NodeOutput{out}, nil
}

// imageStep is one operation with the fields it reads.
type imageStep struct {
	operation string
	fields    map[string]any
}

func editImageItem(ctx context.Context, memory *stepMemory, parameters map[string]any, item workflow.Item, store engine.BinaryStore) (workflow.Item, error) {
	operation := textValue(parameters["operation"], EditImageBorder)
	property := cryptoText(parameters["dataPropertyName"], "data")
	options := mapValue(parameters["options"])
	format := optionText(options, "format", "")
	if format != "" {
		if err := checkImageWriteFormat(format); err != nil {
			return workflow.Item{}, err
		}
	}

	var steps []imageStep
	switch {
	case operation == EditImageInformation:
		return imageInformation(ctx, item, store, property)
	case operation == EditImageMultiStep:
		rows, err := editImageSteps(parameters["operations"])
		if err != nil {
			return workflow.Item{}, err
		}
		for index, row := range rows {
			stepOperation := textValue(row["operation"], EditImageBorder)
			if !containsString(editImageStepOperations, stepOperation) {
				return workflow.Item{}, fmt.Errorf("step %d: %w", index+1, editImageStepUnsupported(stepOperation))
			}
			steps = append(steps, imageStep{operation: stepOperation, fields: row})
		}
		if len(steps) == 0 {
			return workflow.Item{}, fmt.Errorf("a multi-step edit needs at least one operation")
		}
	case containsString(editImageStepOperations, operation):
		steps = []imageStep{{operation: operation, fields: parameters}}
	default:
		return workflow.Item{}, editImageUnsupported(operation)
	}

	// A picture that starts with Create needs no file to start from.
	var canvas *image.RGBA
	sourceFormat, sourceName := "png", ""
	done := 0
	if steps[0].operation != EditImageCreate {
		file, name, err := openImageFile(ctx, store, item, property)
		if err != nil {
			return workflow.Item{}, err
		}
		decoded, decodedFormat, held, err := decodeImage(memory, file, name, steps[0].operation != EditImageResize)
		_ = file.Close()
		if err != nil {
			return workflow.Item{}, err
		}
		sourceName, sourceFormat = name, decodedFormat
		if steps[0].operation == EditImageResize {
			// Made smaller as it is, a photo never takes its four bytes a pixel.
			if canvas, err = resizeImage(ctx, memory, decoded, steps[0].fields); err != nil {
				return workflow.Item{}, stepError(steps, 0, err)
			}
			if canvas != nil {
				memory.letGo(held)
				done = 1
			}
		}
		if canvas == nil {
			if canvas, err = canvasOf(memory, decoded, held); err != nil {
				return workflow.Item{}, err
			}
		}
	}
	for index := done; index < len(steps); index++ {
		if err := ctx.Err(); err != nil {
			return workflow.Item{}, err
		}
		edited, err := applyImageStep(ctx, memory, canvas, steps[index], item, store)
		if err != nil {
			return workflow.Item{}, stepError(steps, index, err)
		}
		if canvas != nil && edited != canvas {
			memory.letGo(pictureBytes(canvas))
		}
		canvas = edited
	}

	fileName := sourceName
	if format == "" {
		format = sourceFormat
		if format == "webp" {
			return workflow.Item{}, fmt.Errorf("the picture is WebP, which Edit Image reads and does not write: choose a format (%s) in the options", joinWithAnd(editImageWriteFormats))
		}
	} else if fileName != "" {
		fileName = strings.TrimSuffix(fileName, path.Ext(fileName)) + "." + format
	}
	fileName = optionText(options, "fileName", fileName)
	if fileName == "" {
		fileName = "image." + format
	}
	if err := memory.take(encodingBytes(canvas, format)); err != nil {
		return workflow.Item{}, noRoomForPicture("a picture", canvas.Rect.Dx(), canvas.Rect.Dy(), err)
	}
	quality := jpeg.DefaultQuality
	if format == "jpeg" {
		var err error
		if quality, err = imageQuality(options["quality"]); err != nil {
			return workflow.Item{}, err
		}
	}
	reference, err := putWritten(store, fileName, "image/"+format, func(file io.Writer) error {
		return encodeImage(file, canvas, format, quality)
	})
	if err != nil {
		return workflow.Item{}, err
	}
	built := cloneItem(item)
	if built.JSON == nil {
		built.JSON = map[string]any{}
	}
	built.Binary = workflow.WithFile(built.Binary, property, reference)
	return built, nil
}

// stepError says which operation of a multi-step edit failed.
func stepError(steps []imageStep, index int, err error) error {
	if len(steps) > 1 {
		return fmt.Errorf("step %d (%s): %w", index+1, steps[index].operation, err)
	}
	return err
}

// checkCanvas refuses a picture with no pixels or with more than the limit.
func checkCanvas(width, height int) error {
	if width < 1 || height < 1 {
		return fmt.Errorf("a picture of %d by %d pixels has nothing in it", width, height)
	}
	if int64(width)*int64(height) > editImageMaxPixels {
		return fmt.Errorf("a picture of %d by %d pixels is over the limit of %d pixels", width, height, editImageMaxPixels)
	}
	return nil
}

func imageInformation(ctx context.Context, item workflow.Item, store engine.BinaryStore, property string) (workflow.Item, error) {
	file, name, err := openImageFile(ctx, store, item, property)
	if err != nil {
		return workflow.Item{}, err
	}
	defer file.Close()
	config, format, err := readImageHeader(file, name)
	if err != nil {
		return workflow.Item{}, err
	}
	built := cloneItem(item)
	built.JSON = map[string]any{
		"format":   strings.ToUpper(format),
		"Geometry": fmt.Sprintf("%dx%d", config.Width, config.Height),
		"size":     map[string]any{"width": float64(config.Width), "height": float64(config.Height)},
	}
	return built, nil
}

// imageNumber reads a numeric field. An expression may hand back text, so a
// numeric string counts; anything else is named rather than read as zero.
func imageNumber(fields map[string]any, key string, fallback float64) (float64, error) {
	var number float64
	switch typed := fields[key].(type) {
	case nil:
		return fallback, nil
	case float64:
		number = typed
	case int:
		number = float64(typed)
	case json.Number:
		parsed, err := typed.Float64()
		if err != nil {
			return 0, fmt.Errorf("%s must be a number, not %q", key, typed.String())
		}
		number = parsed
	case string:
		if strings.TrimSpace(typed) == "" {
			return fallback, nil
		}
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0, fmt.Errorf("%s must be a number, not %q", key, typed)
		}
		number = parsed
	default:
		return 0, fmt.Errorf("%s must be a number", key)
	}
	if math.IsNaN(number) || math.IsInf(number, 0) || math.Abs(number) > 1e9 {
		return 0, fmt.Errorf("%s must be a number a picture can use", key)
	}
	return number, nil
}

// imagePixels reads a field as a whole number of pixels.
func imagePixels(fields map[string]any, key string, fallback float64) (int, error) {
	number, err := imageNumber(fields, key, fallback)
	if err != nil {
		return 0, err
	}
	return int(math.Round(number)), nil
}

// imageColour reads a hex colour. The fourth pair of an eight-digit colour is
// how transparent the colour is, 00 solid and ff invisible, which is how the
// colours an n8n Edit Image node saves are read (its own defaults are a solid
// white #ffffff00 for a new picture and a see-through #ffffffff behind a
// turned one).
func imageColour(fields map[string]any, key, fallback string) (color.NRGBA, error) {
	text := strings.TrimSpace(textValue(fields[key], fallback))
	digits := strings.TrimPrefix(text, "#")
	if len(digits) == 3 || len(digits) == 4 {
		doubled := make([]byte, 0, 8)
		for index := 0; index < len(digits); index++ {
			doubled = append(doubled, digits[index], digits[index])
		}
		digits = string(doubled)
	}
	if !strings.HasPrefix(text, "#") || (len(digits) != 6 && len(digits) != 8) {
		return color.NRGBA{}, fmt.Errorf("%s must be a hex colour such as #ff0000, not %q", key, text)
	}
	parsed, err := strconv.ParseUint(digits, 16, 32)
	if err != nil {
		return color.NRGBA{}, fmt.Errorf("%s must be a hex colour such as #ff0000, not %q", key, text)
	}
	if len(digits) == 6 {
		return color.NRGBA{R: uint8(parsed >> 16), G: uint8(parsed >> 8), B: uint8(parsed), A: 0xFF}, nil
	}
	return color.NRGBA{R: uint8(parsed >> 24), G: uint8(parsed >> 16), B: uint8(parsed >> 8), A: 0xFF - uint8(parsed)}, nil
}

func applyImageStep(ctx context.Context, memory *stepMemory, canvas *image.RGBA, step imageStep, item workflow.Item, store engine.BinaryStore) (*image.RGBA, error) {
	fields := step.fields
	if step.operation == EditImageCreate {
		width, err := imagePixels(fields, "width", 50)
		if err != nil {
			return nil, err
		}
		height, err := imagePixels(fields, "height", 50)
		if err != nil {
			return nil, err
		}
		background, err := imageColour(fields, "backgroundColor", "#ffffff00")
		if err != nil {
			return nil, err
		}
		return filledCanvas(memory, width, height, background)
	}
	if canvas == nil {
		return nil, fmt.Errorf("there is no picture to edit")
	}
	bounds := canvas.Bounds()
	switch step.operation {
	case EditImageResize:
		resized, err := resizeImage(ctx, memory, canvas, fields)
		if resized == nil && err == nil {
			return canvas, nil
		}
		return resized, err

	case EditImageCrop:
		width, err := imagePixels(fields, "width", 500)
		if err != nil {
			return nil, err
		}
		height, err := imagePixels(fields, "height", 500)
		if err != nil {
			return nil, err
		}
		left, err := imagePixels(fields, "positionX", 0)
		if err != nil {
			return nil, err
		}
		top, err := imagePixels(fields, "positionY", 0)
		if err != nil {
			return nil, err
		}
		if width < 1 || height < 1 {
			return nil, fmt.Errorf("the crop's width and height must be at least 1 pixel")
		}
		// The part of the area that lies on the picture is what is kept.
		area := image.Rect(left, top, left+width, top+height).Intersect(bounds)
		if area.Empty() {
			return nil, fmt.Errorf("the crop area at %d,%d lies outside the picture, which is %d by %d pixels", left, top, bounds.Dx(), bounds.Dy())
		}
		cropped, err := newCanvas(memory, area.Dx(), area.Dy())
		if err != nil {
			return nil, err
		}
		draw.Draw(cropped, cropped.Bounds(), canvas, area.Min, draw.Src)
		return cropped, nil

	case EditImageBorder:
		sideWidth, err := imagePixels(fields, "borderWidth", 10)
		if err != nil {
			return nil, err
		}
		sideHeight, err := imagePixels(fields, "borderHeight", 10)
		if err != nil {
			return nil, err
		}
		colour, err := imageColour(fields, "borderColor", "#000000")
		if err != nil {
			return nil, err
		}
		if sideWidth < 0 || sideHeight < 0 {
			return nil, fmt.Errorf("the border's width and height must not be negative")
		}
		framed, err := filledCanvas(memory, bounds.Dx()+2*sideWidth, bounds.Dy()+2*sideHeight, colour)
		if err != nil {
			return nil, err
		}
		draw.Draw(framed, bounds.Add(image.Pt(sideWidth, sideHeight)), canvas, bounds.Min, draw.Src)
		return framed, nil

	case EditImageRotate:
		degrees, err := imageNumber(fields, "rotate", 0)
		if err != nil {
			return nil, err
		}
		background, err := imageColour(fields, "backgroundColor", "#ffffffff")
		if err != nil {
			return nil, err
		}
		return rotateImage(memory, canvas, degrees, background)

	case EditImageBlur:
		reach, err := imageNumber(fields, "blur", 5)
		if err != nil {
			return nil, err
		}
		sigma, err := imageNumber(fields, "sigma", 2)
		if err != nil {
			return nil, err
		}
		if reach < 0 || reach > editImageMaxBlurRadius {
			return nil, fmt.Errorf("blur must be between 0 and %d", editImageMaxBlurRadius)
		}
		if sigma <= 0 || sigma > editImageMaxBlurRadius {
			return nil, fmt.Errorf("sigma must be above 0 and at most %d", editImageMaxBlurRadius)
		}
		return blurImage(ctx, memory, canvas, reach, sigma)

	case EditImageDraw:
		if err := drawImagePrimitive(memory, canvas, fields); err != nil {
			return nil, err
		}
		return canvas, nil

	case EditImageText:
		if err := drawImageText(memory, canvas, fields); err != nil {
			return nil, err
		}
		return canvas, nil

	case EditImageComposite:
		if operator := textValue(fields["operator"], "Over"); operator != "Over" {
			return nil, fmt.Errorf("the composite operator %q is not supported: Edit Image composites with Over", operator)
		}
		property := cryptoText(fields["dataPropertyNameComposite"], "")
		if property == "" {
			return nil, fmt.Errorf("the binary field of the picture to lay over is required")
		}
		left, err := imagePixels(fields, "positionX", 0)
		if err != nil {
			return nil, err
		}
		top, err := imagePixels(fields, "positionY", 0)
		if err != nil {
			return nil, err
		}
		file, name, err := openImageFile(ctx, store, item, property)
		if err != nil {
			return nil, err
		}
		overlay, _, held, err := decodeImage(memory, file, name, false)
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		from := overlay.Bounds()
		line := image.NewRGBA(image.Rect(0, 0, from.Dx(), 1))
		for y := range from.Dy() {
			draw.Draw(line, line.Rect, overlay, from.Min.Add(image.Pt(0, y)), draw.Src)
			draw.Draw(canvas, line.Rect.Add(image.Pt(left, top+y)), line, image.Point{}, draw.Over)
		}
		memory.letGo(held)
		return canvas, nil
	}
	return nil, editImageUnsupported(step.operation)
}

// resizeImage is the picture in the size that the fields ask for, or nil where it has
// that already.
func resizeImage(ctx context.Context, memory *stepMemory, picture image.Image, fields map[string]any) (*image.RGBA, error) {
	width, err := imageNumber(fields, "width", 500)
	if err != nil {
		return nil, err
	}
	height, err := imageNumber(fields, "height", 500)
	if err != nil {
		return nil, err
	}
	size := picture.Bounds().Size()
	target, err := resizeTarget(size.X, size.Y, width, height, textValue(fields["resizeOption"], editImageResizeMaximumArea))
	if err != nil || target == size {
		return nil, err
	}
	return scaleImage(ctx, memory, picture, target.X, target.Y)
}

func filledCanvas(memory *stepMemory, width, height int, colour color.NRGBA) (*image.RGBA, error) {
	canvas, err := newCanvas(memory, width, height)
	if err != nil {
		return nil, err
	}
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(colour), image.Point{}, draw.Src)
	return canvas, nil
}

// resizeTarget is the size a resize produces. Keeping the shape scales both
// sides by one factor and rounds each to the nearest pixel, never below one.
func resizeTarget(sourceWidth, sourceHeight int, width, height float64, option string) (image.Point, error) {
	if width <= 0 || height <= 0 {
		return image.Point{}, fmt.Errorf("the resize width and height must be above 0")
	}
	source := image.Pt(sourceWidth, sourceHeight)
	scaled := func(horizontal, vertical float64) image.Point {
		return image.Pt(
			max(1, int(math.Floor(float64(sourceWidth)*horizontal+0.5))),
			max(1, int(math.Floor(float64(sourceHeight)*vertical+0.5))),
		)
	}
	horizontal, vertical := width/float64(sourceWidth), height/float64(sourceHeight)
	fit := math.Min(horizontal, vertical)
	switch option {
	case editImageResizeIgnoreAspect:
		return scaled(horizontal, vertical), nil
	case editImageResizeMaximumArea:
		return scaled(fit, fit), nil
	case editImageResizeMinimumArea:
		cover := math.Max(horizontal, vertical)
		return scaled(cover, cover), nil
	case editImageResizeOnlyLarger:
		if float64(sourceWidth) > width || float64(sourceHeight) > height {
			return scaled(fit, fit), nil
		}
		return source, nil
	case editImageResizeOnlySmaller:
		if float64(sourceWidth) < width && float64(sourceHeight) < height {
			return scaled(fit, fit), nil
		}
		return source, nil
	case editImageResizePercent:
		return scaled(width/100, height/100), nil
	default:
		return image.Point{}, fmt.Errorf("the resize option %q is not supported: it is ignoreAspectRatio, maximumArea, minimumArea, onlyIfLarger, onlyIfSmaller or percent", option)
	}
}

// rotateImage turns the picture clockwise. A quarter turn moves pixels and
// loses nothing; any other angle is resampled onto a canvas large enough to
// hold the turned picture, with the background showing in the corners.
func rotateImage(memory *stepMemory, source *image.RGBA, degrees float64, background color.NRGBA) (*image.RGBA, error) {
	turn := math.Mod(degrees, 360)
	if turn < 0 {
		turn += 360
	}
	width, height := source.Bounds().Dx(), source.Bounds().Dy()
	switch turn {
	case 0:
		return source, nil
	case 90, 270:
		turned, err := newCanvas(memory, height, width)
		if err != nil {
			return nil, err
		}
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				if turn == 90 {
					turned.SetRGBA(height-1-y, x, source.RGBAAt(x, y))
				} else {
					turned.SetRGBA(y, width-1-x, source.RGBAAt(x, y))
				}
			}
		}
		return turned, nil
	case 180:
		turned, err := newCanvas(memory, width, height)
		if err != nil {
			return nil, err
		}
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				turned.SetRGBA(width-1-x, height-1-y, source.RGBAAt(x, y))
			}
		}
		return turned, nil
	}
	sine, cosine := math.Sincos(turn * math.Pi / 180)
	// The tolerance keeps a float a hair over a whole number from adding a
	// pixel to the canvas.
	const tolerance = 1e-9
	turnedWidth := int(math.Ceil(math.Abs(float64(width)*cosine) + math.Abs(float64(height)*sine) - tolerance))
	turnedHeight := int(math.Ceil(math.Abs(float64(width)*sine) + math.Abs(float64(height)*cosine) - tolerance))
	turned, err := filledCanvas(memory, turnedWidth, turnedHeight, background)
	if err != nil {
		return nil, err
	}
	// With y pointing down this matrix turns clockwise; the offsets carry the
	// picture's centre to the new canvas's centre.
	centreX, centreY := float64(width)/2, float64(height)/2
	matrix := f64.Aff3{
		cosine, -sine, float64(turnedWidth)/2 - cosine*centreX + sine*centreY,
		sine, cosine, float64(turnedHeight)/2 - sine*centreX - cosine*centreY,
	}
	draw.BiLinear.Transform(turned, matrix, source, source.Bounds(), draw.Over, nil)
	return turned, nil
}

// blurImage is a Gaussian blur, run across the rows and then down the columns.
// It overwrites the picture. The kernel reaches `reach` pixels each way; a reach of 0
// takes three sigmas, past which a Gaussian adds nothing visible.
func blurImage(ctx context.Context, memory *stepMemory, source *image.RGBA, reach, sigma float64) (*image.RGBA, error) {
	half := int(math.Ceil(reach))
	if half == 0 {
		half = int(math.Ceil(3 * sigma))
	}
	kernel := make([]float64, 2*half+1)
	total := 0.0
	for index := range kernel {
		distance := float64(index - half)
		kernel[index] = math.Exp(-(distance * distance) / (2 * sigma * sigma))
		total += kernel[index]
	}
	for index := range kernel {
		kernel[index] /= total
	}

	width, height := source.Bounds().Dx(), source.Bounds().Dy()
	across, err := newCanvas(memory, width, height)
	if err != nil {
		return nil, err
	}
	defer memory.letGo(pictureBytes(across))
	// pass blurs along one axis: `along` is the distance in bytes between
	// neighbours on that axis, and `count` how many pixels the axis holds.
	pass := func(from, to *image.RGBA, along, count int, position func(x, y int) int) error {
		for y := 0; y < height; y++ {
			if y%32 == 0 {
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			for x := 0; x < width; x++ {
				at := y*from.Stride + x*4
				here := position(x, y)
				var sums [4]float64
				for index, weight := range kernel {
					// The edge pixel stands in for everything past the edge.
					neighbour := min(max(here+index-half, 0), count-1)
					pixel := at + (neighbour-here)*along
					sums[0] += weight * float64(from.Pix[pixel])
					sums[1] += weight * float64(from.Pix[pixel+1])
					sums[2] += weight * float64(from.Pix[pixel+2])
					sums[3] += weight * float64(from.Pix[pixel+3])
				}
				for channel, sum := range sums {
					to.Pix[at+channel] = uint8(math.Min(255, sum+0.5))
				}
			}
		}
		return nil
	}
	if err := pass(source, across, 4, width, func(x, _ int) int { return x }); err != nil {
		return nil, err
	}
	if err := pass(across, source, source.Stride, height, func(_, y int) int { return y }); err != nil {
		return nil, err
	}
	return source, nil
}

// editImageFont is Go Regular, parsed once. The typeface ships inside
// golang.org/x/image under the Go project's own BSD licence, so text renders
// the same on every install and no font file is read from the host.
var editImageFont = sync.OnceValues(func() (*opentype.Font, error) {
	return opentype.Parse(goregular.TTF)
})

func drawImageText(memory *stepMemory, canvas *image.RGBA, fields map[string]any) error {
	size, err := imageNumber(fields, "fontSize", 18)
	if err != nil {
		return err
	}
	if size <= 0 || size > editImageMaxFontSize {
		return fmt.Errorf("fontSize must be above 0 and at most %d", editImageMaxFontSize)
	}
	colour, err := imageColour(fields, "fontColor", "#000000")
	if err != nil {
		return err
	}
	left, err := imageNumber(fields, "positionX", 50)
	if err != nil {
		return err
	}
	baseline, err := imageNumber(fields, "positionY", 50)
	if err != nil {
		return err
	}
	lineLength, err := imagePixels(fields, "lineLength", 80)
	if err != nil {
		return err
	}
	parsed, err := editImageFont()
	if err != nil {
		return fmt.Errorf("the built-in typeface could not be read: %w", err)
	}
	// The largest letter is drawn on its own first.
	letter := int64(9 * size * size)
	if err := memory.take(letter); err != nil {
		return err
	}
	defer memory.letGo(letter)
	// At 72 dots an inch a point is a pixel, so the size is in pixels.
	face, err := opentype.NewFace(parsed, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return fmt.Errorf("the built-in typeface could not be sized: %w", err)
	}
	defer face.Close()
	drawer := font.Drawer{Dst: canvas, Src: image.NewUniform(colour), Face: face}
	lineHeight := face.Metrics().Height
	for index, line := range wrapImageText(textValue(fields["text"], ""), lineLength) {
		drawer.Dot = fixed.Point26_6{
			X: fixed.Int26_6(math.Round(left * 64)),
			Y: fixed.Int26_6(math.Round(baseline*64)) + lineHeight.Mul(fixed.I(index)),
		}
		drawer.DrawString(line)
	}
	return nil
}

// wrapImageText breaks text into lines of at most `limit` characters, at
// spaces. A line break in the text is kept, and a single word longer than the
// limit stays whole on a line of its own.
func wrapImageText(text string, limit int) []string {
	lines := make([]string, 0)
	for _, paragraph := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if limit < 1 || len([]rune(paragraph)) <= limit {
			lines = append(lines, paragraph)
			continue
		}
		current := ""
		for _, word := range strings.Fields(paragraph) {
			switch {
			case current == "":
				current = word
			case len([]rune(current))+1+len([]rune(word)) <= limit:
				current += " " + word
			default:
				lines = append(lines, current)
				current = word
			}
		}
		lines = append(lines, current)
	}
	return lines
}

func encodeImage(file io.Writer, canvas *image.RGBA, format string, quality int) error {
	var err error
	switch format {
	case "png":
		err = png.Encode(file, canvas)
	case "jpeg":
		err = jpeg.Encode(file, canvas, &jpeg.Options{Quality: quality})
	case "gif":
		err = gif.Encode(file, canvas, nil)
	case "bmp":
		err = bmp.Encode(file, canvas)
	case "tiff":
		err = tiff.Encode(file, canvas, &tiff.Options{Compression: tiff.Deflate})
	default:
		return checkImageWriteFormat(format)
	}
	if err != nil {
		return fmt.Errorf("the picture could not be written as %s: %w", format, err)
	}
	return nil
}

// imageQuality reads the quality that a JPEG picture is written in.
func imageQuality(quality any) (int, error) {
	if quality == nil {
		return jpeg.DefaultQuality, nil
	}
	chosen, err := imageNumber(map[string]any{"quality": quality}, "quality", float64(jpeg.DefaultQuality))
	if err != nil {
		return 0, err
	}
	if chosen < 0 || chosen > 100 {
		return 0, fmt.Errorf("quality must be between 0 and 100")
	}
	return max(1, int(math.Round(chosen))), nil
}
