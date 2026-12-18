package helper

import "testing"

func TestHasOutputDelta(t *testing.T) {
	for data, want := range map[string]bool{
		`{"choices":[{"delta":{"role":"assistant"}}]}`: false,
		`{"choices":[{"delta":{"content":"a"}}]}`: true,
		`{"type":"response.output_text.delta","delta":"x"}`: true,
		`{"usage":{"completion_tokens":1}}`: false,
		`{"type":"content_block_delta","delta":{"thinking":"x"}}`: true,
	} {
		if hasOutputDelta(data) != want {
			t.Errorf("unexpected classification for %s", data)
		}
	}
}
