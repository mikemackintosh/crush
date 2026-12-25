package styles

import (
	"testing"

	"github.com/lucasb-eyer/go-colorful"
	"github.com/stretchr/testify/require"
)

// The stacked context bar tells its segments apart by color alone, and theme
// roles are allowed to share a color. Two kinds must not.
func TestContextKindsAreDistinct(t *testing.T) {
	t.Parallel()
	for name, s := range map[string]Styles{"pantera": CharmtonePantera(), "obsidiana": HypercrushObsidiana()} {
		kinds := s.Dialog.Context.Kinds
		require.Len(t, kinds, 8, name)
		for i := range kinds {
			for j := range i {
				a, _ := colorful.MakeColor(kinds[i])
				b, _ := colorful.MakeColor(kinds[j])
				require.Greater(t, a.DistanceLab(b), 0.1, "%s: kinds %d and %d", name, i, j)
			}
		}
	}
}
