/*
Copyright 2026 The pdfcpu Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package primitives

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	corefont "github.com/pdfcpu/pdfcpu/pkg/font"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/color"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

func TestFormFontAcceptsFractionalSize(t *testing.T) {
	var f FormFont
	if err := json.Unmarshal([]byte(`{"name":"Helvetica","size":10.125}`), &f); err != nil {
		t.Fatal(err)
	}
	if f.Size != 10.125 {
		t.Fatalf("font size = %g, want 10.125", f.Size)
	}
}

func TestTextFieldCombEscapesEachCell(t *testing.T) {
	ctx, err := model.NewContext(strings.NewReader(""), model.NewDefaultConfiguration())
	if err != nil {
		t.Fatal(err)
	}

	tf := TextField{
		Value:       "A(B",
		Comb:        true,
		MaxLen:      3,
		BoundingBox: types.RectForDim(60, 20),
		Font: &FormFont{
			Name: "Helvetica",
			Size: 10,
			col:  &color.Black,
		},
		fontID: "Helv",
	}

	bb, err := tf.renderN(t.Context(), ctx.XRefTable)
	if err != nil {
		t.Fatal(err)
	}

	content := string(bb)
	if strings.Contains(content, `(\) Tj`) {
		t.Fatalf("comb appearance splits escaped PDF string literal: %s", content)
	}
	if !strings.Contains(content, `(\() Tj`) {
		t.Fatalf("comb appearance missing escaped left parenthesis cell: %s", content)
	}
	if got := strings.Count(content, " Tj "); got != 3 {
		t.Fatalf("comb appearance Tj count = %d, want 3: %s", got, content)
	}
}

func TestTextFieldAppearanceBorder(t *testing.T) {
	tests := []struct {
		name       string
		border     types.Array
		color      bool
		wantBorder string
	}{
		{name: "default border", color: true, wantBorder: "0.00 0.00 0.00 RG 1.00 w 0.50 0.50 59.00 19.00 re s"},
		{name: "explicit border", border: types.NewNumberArray(0, 0, 2), color: true, wantBorder: "0.00 0.00 0.00 RG 2.00 w 1.00 1.00 58.00 18.00 re s"},
		{name: "zero width", border: types.NewNumberArray(0, 0, 0), color: true},
		{name: "no border color"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, err := model.NewContext(strings.NewReader(""), model.NewStatelessConfiguration())
			if err != nil {
				t.Fatal(err)
			}
			d := types.Dict{"Rect": types.NewNumberArray(0, 0, 60, 20)}
			if tt.border != nil {
				d["Border"] = tt.border
			}
			if tt.color {
				d["MK"] = types.Dict{"BC": types.NewNumberArray(0, 0, 0)}
			}
			tf, _, err := NewTextField(t.Context(), ctx, d, "Grüße", true, false, 0, nil, types.NewIndirectRef(1, 0), nil)
			if err != nil {
				t.Fatal(err)
			}
			tf.Font = &FormFont{Name: "Helvetica", Size: 10, col: &color.Black}
			tf.fontID = "Helv"
			content, err := tf.renderN(t.Context(), ctx.XRefTable)
			if err != nil {
				t.Fatal(err)
			}
			if tt.wantBorder != "" && !strings.Contains(string(content), tt.wantBorder) {
				t.Fatalf("appearance missing border %q: %s", tt.wantBorder, content)
			}
			background, _, _ := strings.Cut(string(content), "/Tx BMC")
			if tt.wantBorder == "" && strings.Contains(background, " RG ") {
				t.Fatalf("unexpected border: %s", content)
			}
			if !strings.Contains(string(content), "("+model.DecodeUTF8ToByte("Grüße")+") Tj") {
				t.Fatalf("appearance missing text: %s", content)
			}
		})
	}
}

func TestTextFieldAppearanceAppliesFontEncodingDifferences(t *testing.T) {
	ctx, err := model.NewContext(strings.NewReader(""), model.NewDefaultConfiguration())
	if err != nil {
		t.Fatal(err)
	}
	indRef := types.NewIndirectRef(7, 0)
	ctx.XRefTable.Table[7] = model.NewXRefTableEntryGen0(types.Dict{
		"Subtype":  types.Name("Type1"),
		"BaseFont": types.Name("Courier"),
		"Encoding": types.Dict{
			"BaseEncoding": types.Name("WinAnsiEncoding"),
			"Differences":  types.Array{types.Integer(65), types.Name("B"), types.Name("A")},
		},
	})

	fontName, _, _, err := FormFontDetails(t.Context(), ctx.XRefTable, *indRef)
	if err != nil {
		t.Fatal(err)
	}
	f := &FormFont{Name: fontName, Size: 10, col: &color.Black, FillFont: true}
	if err := applyFormFontEncoding(ctx.XRefTable, f, indRef); err != nil {
		t.Fatal(err)
	}
	tf := TextField{
		Value:       "AB COMPANY",
		BoundingBox: types.RectForDim(120, 20),
		Font:        f,
		fontID:      "Courier",
	}

	bb, err := tf.renderN(t.Context(), ctx.XRefTable)
	if err != nil {
		t.Fatal(err)
	}
	if content := string(bb); !strings.Contains(content, "(BA COMPBNY) Tj") {
		t.Fatalf("appearance does not apply font encoding Differences: %s", content)
	}
}

func TestTextFieldLinesEncodeCoreFontText(t *testing.T) {
	ctx, err := model.NewContext(strings.NewReader(""), model.NewStatelessConfiguration())
	if err != nil {
		t.Fatal(err)
	}
	want := model.DecodeUTF8ToByte("Grüße")
	for _, multiline := range []bool{false, true} {
		lines, err := textFieldLines(t.Context(), ctx.XRefTable, "Grüße", "Helvetica", 12, multiline, 300)
		if err != nil {
			t.Fatal(err)
		}
		if len(lines) != 1 || lines[0] != want {
			t.Errorf("multiline=%t: got %q, want [%q]", multiline, lines, want)
		}
	}
}

func TestTextFieldMetricsUseStatelessRepository(t *testing.T) {
	useMissingGlobalFontDirectory(t)
	ctx, err := model.NewContext(strings.NewReader(""), model.NewStatelessConfiguration())
	if err != nil {
		t.Fatal(err)
	}
	tf := TextField{
		Value:       "text",
		BoundingBox: types.RectForDim(60, 20),
		Font: &FormFont{
			Name: "Demo",
			Size: 10,
			col:  &color.Black,
		},
		fontID: "F0",
	}

	if _, err := tf.renderN(t.Context(), ctx.XRefTable); !errors.Is(err, corefont.ErrUnknownFont) {
		t.Fatalf("expected %v, got %v", corefont.ErrUnknownFont, err)
	}
	if _, err := textFieldLines(t.Context(), ctx.XRefTable, "text", "Demo", 10, true, 60); !errors.Is(err, corefont.ErrUnknownFont) {
		t.Fatalf("expected %v from multiline wrapping, got %v", corefont.ErrUnknownFont, err)
	}
	if err := tf.renderLines(
		t.Context(),
		ctx.XRefTable,
		ctx.XRefTable.FontRepository(),
		0,
		10,
		60,
		10,
		[]string{"text"},
		io.Discard,
	); !errors.Is(err, corefont.ErrUnknownFont) {
		t.Fatalf("expected %v from text bounding box, got %v", corefont.ErrUnknownFont, err)
	}
}
