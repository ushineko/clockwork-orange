package sdgen

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Spec 034 R5: each platform offers the CPU and the GPU backend its library
// was built with; macOS "auto" names Metal.
func TestResolveBackend(t *testing.T) {
	cases := []struct {
		goos, in, want string
		wantErr        bool
	}{
		{"linux", "", "", false},
		{"linux", "auto", "", false},
		{"linux", "cpu", "cpu", false},
		{"linux", "vulkan", "vulkan", false},
		{"linux", "metal", "", true},
		{"windows", "auto", "", false},
		{"windows", "vulkan", "vulkan", false},
		{"windows", "metal", "", true},
		{"darwin", "auto", "metal", false},
		{"darwin", "", "metal", false},
		{"darwin", "metal", "metal", false},
		{"darwin", "cpu", "cpu", false},
		{"darwin", "vulkan", "", true},
		{"linux", "cuda", "", true},
	}
	for _, c := range cases {
		got, err := ResolveBackend(c.goos, c.in)
		if c.wantErr {
			require.Error(t, err, "%s/%s", c.goos, c.in)
			require.Contains(t, err.Error(), c.goos)
			continue
		}
		require.NoError(t, err, "%s/%s", c.goos, c.in)
		require.Equal(t, c.want, got, "%s/%s", c.goos, c.in)
	}
}

func TestResolveBackendNamesThePlatformGPU(t *testing.T) {
	_, err := ResolveBackend("darwin", "vulkan")
	require.ErrorContains(t, err, "want auto, cpu or metal")
	_, err = ResolveBackend("windows", "metal")
	require.ErrorContains(t, err, "want auto, cpu or vulkan")
}
