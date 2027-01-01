package main

import "testing"

func TestMetadataIdentity(t *testing.T) {
	for _, data := range []string{`[{"SourceFile":"wrong"}]`, `[]`, `[{"SourceFile":"a"},{"SourceFile":"a"}]`} {
		if _, e := indexRows([]byte(data), []string{"a"}); e == nil {
			t.Fatal(data)
		}
	}
}
