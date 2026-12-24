package container

import (
	"testing"

	"github.com/DataDog/tare/internal/oci"
)

func TestExecPATH(t *testing.T) {
	tests := []struct {
		name     string
		userEnv  []string
		imageEnv []string
		want     string
	}{
		{"image PATH", nil, []string{"PATH=/opt/bin:/bin"}, HarnessBinDir + ":/opt/bin:/bin"},
		{"image without PATH", []string{"FOO=bar"}, nil, HarnessBinDir + ":" + DefaultContainerPATH},
		{"user PATH is used as is", []string{"PATH=/custom"}, []string{"PATH=/opt/bin"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := execPATH(tt.userEnv, &oci.ImageConfig{Env: tt.imageEnv}); got != tt.want {
				t.Errorf("execPATH = %q, want %q", got, tt.want)
			}
		})
	}
}
