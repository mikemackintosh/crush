package agent

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCompactionThreshold(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		cw, reply, want int64
	}{
		"large window, reply not counted": {400_000, 0, 20_000},
		"small window, reply not counted": {100_000, 0, 20_000},
		// A 20k reserve here let prompts pass 367k, where the server refuses
		// prompt + 32k of reply, without ever compacting.
		"large window reserves the reply": {400_000, 32_768, 52_768},
		"small window reserves the reply": {128_000, 16_384, 36_384},
		"small reply keeps the ratio":     {200_000, 4_096, 40_000},
		// Reserving the whole window would compact after every step.
		"reply as large as the window": {128_000, 128_000, 64_000},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, compactionThreshold(tc.cw, tc.reply))
		})
	}
}
