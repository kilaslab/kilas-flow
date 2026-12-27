package nodes

import (
	"fmt"
	"image"
	"math"

	"golang.org/x/image/draw"
	"golang.org/x/image/vector"
)

// The shapes the draw operation draws, as n8n names them.
const (
	editImagePrimitiveCircle    = "circle"
	editImagePrimitiveLine      = "line"
	editImagePrimitiveRectangle = "rectangle"
)

// editImageMaxCurvePoints caps the points one curve is flattened into, so a
// circle a billion pixels wide costs a bounded amount of work.
const editImageMaxCurvePoints = 1 << 16

func checkImagePrimitive(primitive string) error {
	switch primitive {
	case editImagePrimitiveCircle, editImagePrimitiveLine, editImagePrimitiveRectangle:
		return nil
	}
	return fmt.Errorf("the primitive %q is not supported: Edit Image draws a circle, a line or a rectangle", primitive)
}

// drawImagePrimitive draws one shape over the picture, blended over what is
// there and with smoothed edges, as n8n's canvas does: a circle filled around
// the start out to the end, a line one pixel wide from the start to the end,
// and a rectangle filled between the two as opposite corners, its corners
// rounded by the corner radius.
func drawImagePrimitive(memory *stepMemory, canvas *image.RGBA, fields map[string]any) error {
	primitive := textValue(fields["primitive"], editImagePrimitiveRectangle)
	if err := checkImagePrimitive(primitive); err != nil {
		return err
	}
	colour, err := imageColour(fields, "color", "#ff000000")
	if err != nil {
		return err
	}
	var coordinates [4]float64
	for index, key := range []string{"startPositionX", "startPositionY", "endPositionX", "endPositionY"} {
		fallback := 50.0
		if index > 1 {
			fallback = 250
		}
		if coordinates[index], err = imageNumber(fields, key, fallback); err != nil {
			return err
		}
	}
	startX, startY, endX, endY := coordinates[0], coordinates[1], coordinates[2], coordinates[3]

	var shape [][2]float64
	switch primitive {
	case editImagePrimitiveLine:
		shape = linePolygon(startX, startY, endX, endY, 1)
	case editImagePrimitiveCircle:
		radius := math.Hypot(endX-startX, endY-startY)
		shape = arcPoints(nil, startX, startY, radius, 0, 2*math.Pi)
	case editImagePrimitiveRectangle:
		radius, err := imageNumber(fields, "cornerRadius", 0)
		if err != nil {
			return err
		}
		shape = roundedRectangle(math.Min(startX, endX), math.Min(startY, endY), math.Abs(endX-startX), math.Abs(endY-startY), math.Max(0, radius))
	}
	bounds := canvas.Bounds()
	// Only the part of the shape on the picture is drawn, and clipping it to
	// the picture first keeps a shape far off it from costing a row of work
	// for every pixel between.
	shape = clipPolygon(shape, float64(bounds.Min.X)-1, float64(bounds.Min.Y)-1, float64(bounds.Max.X)+1, float64(bounds.Max.Y)+1)
	if len(shape) < 3 {
		return nil
	}
	// Only the pixels under the clipped shape are rasterized: a mask the
	// size of the whole picture would cost a large picture's worth of memory
	// for a dot.
	area := polygonBounds(shape).Intersect(bounds)
	if area.Empty() {
		return nil
	}
	mask := 8 * int64(area.Dx()) * int64(area.Dy())
	if err := memory.take(mask); err != nil {
		return noRoomForPicture("a shape", area.Dx(), area.Dy(), err)
	}
	defer memory.letGo(mask)
	rasterizer := vector.NewRasterizer(area.Dx(), area.Dy())
	rasterizer.DrawOp = draw.Over
	originX, originY := float64(area.Min.X), float64(area.Min.Y)
	rasterizer.MoveTo(float32(shape[0][0]-originX), float32(shape[0][1]-originY))
	for _, point := range shape[1:] {
		rasterizer.LineTo(float32(point[0]-originX), float32(point[1]-originY))
	}
	rasterizer.ClosePath()
	rasterizer.Draw(canvas, area, image.NewUniform(colour), image.Point{})
	return nil
}

// polygonBounds is the smallest rectangle of whole pixels that holds every
// point of a polygon.
func polygonBounds(points [][2]float64) image.Rectangle {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, point := range points {
		minX, maxX = math.Min(minX, point[0]), math.Max(maxX, point[0])
		minY, maxY = math.Min(minY, point[1]), math.Max(maxY, point[1])
	}
	if !(minX <= maxX && minY <= maxY) {
		return image.Rectangle{}
	}
	return image.Rect(int(math.Floor(minX)), int(math.Floor(minY)), int(math.Ceil(maxX)), int(math.Ceil(maxY)))
}

// linePolygon is the area a stroke of the given width covers along a line,
// with flat ends at the two points, as a canvas strokes a line. A line with
// no length covers nothing.
func linePolygon(startX, startY, endX, endY, width float64) [][2]float64 {
	length := math.Hypot(endX-startX, endY-startY)
	if length == 0 {
		return nil
	}
	offsetX := -(endY - startY) / length * width / 2
	offsetY := (endX - startX) / length * width / 2
	return [][2]float64{
		{startX + offsetX, startY + offsetY}, {endX + offsetX, endY + offsetY},
		{endX - offsetX, endY - offsetY}, {startX - offsetX, startY - offsetY},
	}
}

// arcPoints appends the points of an arc, clockwise on the screen from one
// angle to another, close enough together that the chords stray from the
// curve by under a twentieth of a pixel.
func arcPoints(points [][2]float64, centreX, centreY, radius, from, to float64) [][2]float64 {
	if radius <= 0 {
		return append(points, [2]float64{centreX, centreY})
	}
	sweep := to - from
	// A chord across an angle a strays from the arc by r(1 - cos(a/2)).
	step := 2 * math.Acos(math.Max(-1, 1-0.05/radius))
	// The count is clamped while it is still a float: a radius so large
	// that the step rounds to nothing makes it infinite, and converting an
	// infinite or NaN float to an int gives no particular number.
	count := math.Ceil(math.Abs(sweep) / step)
	if !(count < editImageMaxCurvePoints) {
		count = editImageMaxCurvePoints
	}
	segments := max(int(count), 1)
	for index := 0; index <= segments; index++ {
		angle := from + sweep*float64(index)/float64(segments)
		points = append(points, [2]float64{centreX + radius*math.Cos(angle), centreY + radius*math.Sin(angle)})
	}
	return points
}

// roundedRectangle is a rectangle's outline with its corners rounded. A
// radius longer than half the shorter side is cut to it, as a canvas scales
// radii that do not fit; a rectangle with no width or height covers nothing.
func roundedRectangle(left, top, width, height, radius float64) [][2]float64 {
	if width <= 0 || height <= 0 {
		return nil
	}
	radius = math.Min(radius, math.Min(width, height)/2)
	right, bottom := left+width, top+height
	if radius == 0 {
		return [][2]float64{{left, top}, {right, top}, {right, bottom}, {left, bottom}}
	}
	points := make([][2]float64, 0, 64)
	points = arcPoints(points, right-radius, top+radius, radius, -math.Pi/2, 0)
	points = arcPoints(points, right-radius, bottom-radius, radius, 0, math.Pi/2)
	points = arcPoints(points, left+radius, bottom-radius, radius, math.Pi/2, math.Pi)
	points = arcPoints(points, left+radius, top+radius, radius, math.Pi, 3*math.Pi/2)
	return points
}

// clipPolygon cuts a polygon to a rectangle, one edge at a time
// (Sutherland-Hodgman). Filling what is left covers the same pixels inside
// the rectangle as filling the whole polygon.
func clipPolygon(points [][2]float64, minX, minY, maxX, maxY float64) [][2]float64 {
	type edge struct {
		inside    func(point [2]float64) bool
		intersect func(a, b [2]float64) [2]float64
	}
	atX := func(a, b [2]float64, x float64) [2]float64 {
		return [2]float64{x, a[1] + (b[1]-a[1])*(x-a[0])/(b[0]-a[0])}
	}
	atY := func(a, b [2]float64, y float64) [2]float64 {
		return [2]float64{a[0] + (b[0]-a[0])*(y-a[1])/(b[1]-a[1]), y}
	}
	edges := []edge{
		{func(p [2]float64) bool { return p[0] >= minX }, func(a, b [2]float64) [2]float64 { return atX(a, b, minX) }},
		{func(p [2]float64) bool { return p[0] <= maxX }, func(a, b [2]float64) [2]float64 { return atX(a, b, maxX) }},
		{func(p [2]float64) bool { return p[1] >= minY }, func(a, b [2]float64) [2]float64 { return atY(a, b, minY) }},
		{func(p [2]float64) bool { return p[1] <= maxY }, func(a, b [2]float64) [2]float64 { return atY(a, b, maxY) }},
	}
	for _, clip := range edges {
		if len(points) == 0 {
			return nil
		}
		next := make([][2]float64, 0, len(points)+4)
		previous := points[len(points)-1]
		for _, current := range points {
			switch {
			case clip.inside(current):
				if !clip.inside(previous) {
					next = append(next, clip.intersect(previous, current))
				}
				next = append(next, current)
			case clip.inside(previous):
				next = append(next, clip.intersect(previous, current))
			}
			previous = current
		}
		points = next
	}
	return points
}
