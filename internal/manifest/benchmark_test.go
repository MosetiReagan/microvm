package manifest

import (
	"encoding/json"
	"testing"
)

func BenchmarkManifestValidation(b *testing.B) {
	m := validManifest()
	data, _ := json.Marshal(m)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}
