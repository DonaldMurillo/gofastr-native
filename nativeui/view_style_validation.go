package nativeui

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

func validateViewStyle(s ViewStyle) error {
	if s.Background != nil {
		if err := validateFill(*s.Background); err != nil {
			return err
		}
	}
	switch s.Blur {
	case "", "dark", "ultra-thin-dark", "light", "system":
	default:
		return fmt.Errorf("nativeui: unsupported blur style %q", s.Blur)
	}
	if s.Border != nil {
		if s.Border.ColorHex != "" && !validHexColor(s.Border.ColorHex) {
			return fmt.Errorf("nativeui: invalid border colorHex %q", s.Border.ColorHex)
		}
		if s.Border.Gradient != nil {
			if err := validateGradient(*s.Border.Gradient); err != nil {
				return err
			}
		}
		if !validNonNeg(s.Border.Width, 32) || !validNonNeg(s.Border.Radius, 512) {
			return errors.New("nativeui: invalid border dimensions")
		}
	}
	if s.Shadow != nil {
		if !validHexColor(s.Shadow.ColorHex) {
			return fmt.Errorf("nativeui: invalid shadow colorHex %q", s.Shadow.ColorHex)
		}
		if !validNonNeg(s.Shadow.Radius, 128) || !validUnit(s.Shadow.Opacity) ||
			!validRange(s.Shadow.DX, -128, 128) || !validRange(s.Shadow.DY, -128, 128) {
			return errors.New("nativeui: invalid shadow parameters")
		}
	}
	if s.Padding != nil {
		if !validNonNeg(s.Padding.Top, 256) || !validNonNeg(s.Padding.Leading, 256) ||
			!validNonNeg(s.Padding.Bottom, 256) || !validNonNeg(s.Padding.Trailing, 256) {
			return errors.New("nativeui: invalid padding")
		}
	}
	if !validNonNeg(s.Flex, 100) || !validNonNeg(s.Width, 4096) || !validNonNeg(s.Height, 4096) ||
		!validNonNeg(s.MinWidth, 4096) || !validNonNeg(s.MinHeight, 4096) ||
		!validNonNeg(s.MaxWidth, 4096) || !validNonNeg(s.MaxHeight, 4096) {
		return errors.New("nativeui: invalid view dimensions")
	}
	if s.Opacity != nil && !validUnit(*s.Opacity) {
		return errors.New("nativeui: invalid view opacity")
	}
	if !validRange(s.RotationDeg, -360, 360) {
		return errors.New("nativeui: rotationDeg must be between -360 and 360")
	}
	if s.Scale != 0 && !validRange(s.Scale, 0.05, 10) {
		return errors.New("nativeui: invalid view scale")
	}
	if !validRange(s.OffsetX, -2048, 2048) || !validRange(s.OffsetY, -2048, 2048) {
		return errors.New("nativeui: invalid view offset")
	}
	if s.AspectRatio != 0 && !validRange(s.AspectRatio, 0.01, 100) {
		return errors.New("nativeui: aspectRatio must be between 0.01 and 100")
	}
	if !validUnit(s.WidthFraction) || !validUnit(s.HeightFraction) {
		return errors.New("nativeui: widthFraction and heightFraction must be in (0, 1]")
	}
	switch s.ClipShape {
	case "", "circle", "capsule", "rounded-rect":
	default:
		return fmt.Errorf("nativeui: unsupported clipShape %q", s.ClipShape)
	}
	return nil
}

func validateTextStyle(t TextStyle) error {
	if t.Size != 0 && !validRange(t.Size, 6, 200) {
		return errors.New("nativeui: text size must be between 6 and 200")
	}
	switch t.Weight {
	case "", "light", "regular", "medium", "semibold", "bold", "heavy":
	default:
		return fmt.Errorf("nativeui: unsupported text weight %q", t.Weight)
	}
	if t.ColorHex != "" && !validHexColor(t.ColorHex) {
		return fmt.Errorf("nativeui: invalid text colorHex %q", t.ColorHex)
	}
	switch t.Align {
	case "", "leading", "center", "trailing":
	default:
		return fmt.Errorf("nativeui: unsupported text align %q", t.Align)
	}
	if t.Shadow != nil {
		if !validHexColor(t.Shadow.ColorHex) {
			return fmt.Errorf("nativeui: invalid text shadow colorHex %q", t.Shadow.ColorHex)
		}
		if !validNonNeg(t.Shadow.Radius, 64) || !validUnit(t.Shadow.Opacity) ||
			!validRange(t.Shadow.DX, -64, 64) || !validRange(t.Shadow.DY, -64, 64) {
			return errors.New("nativeui: invalid text shadow parameters")
		}
	}
	return nil
}

var vectorCoordinate = regexp.MustCompile(`^-?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)`)

func validateVectorPath(path string) error {
	if len(path) == 0 || len(path) > maxVectorPathBytes {
		return errors.New("nativeui: vector pathData must be 1..1024 bytes")
	}
	path = strings.TrimLeft(path, " ")
	if !strings.HasPrefix(path, "M") {
		return errors.New("nativeui: vector pathData must begin with an absolute M command")
	}
	var command byte
	arity, operands := 0, 0
	badOperands := func() error {
		return fmt.Errorf("nativeui: invalid vector pathData operands for %c", command)
	}
	for len(path) > 0 {
		remaining := strings.TrimLeft(path, " ")
		separated := len(remaining) != len(path)
		path = remaining
		if path == "" {
			break
		}
		nextArity := 0
		switch path[0] {
		case 'M', 'L':
			nextArity = 2
		case 'Q':
			nextArity = 4
		case 'C':
			nextArity = 6
		case 'Z':
		default:
			if arity == 0 {
				return badOperands()
			}
			if path[0] == ',' && operands > 0 {
				path = strings.TrimLeft(path[1:], " ")
				separated = true
			}
			token := vectorCoordinate.FindString(path)
			if token == "" || (operands > 0 && !separated && token[0] != '-') {
				return badOperands()
			}
			value, err := strconv.ParseFloat(token, 64)
			if err != nil || !validRange(value, -1024, 1024) {
				return errors.New("nativeui: vector pathData coordinates must be between -1024 and 1024")
			}
			operands++
			path = path[len(token):]
			continue
		}
		if arity != 0 && (operands == 0 || operands%arity != 0) {
			return badOperands()
		}
		command, arity, operands = path[0], nextArity, 0
		path = path[1:]
	}
	if arity != 0 && (operands == 0 || operands%arity != 0) {
		return badOperands()
	}
	return nil
}
