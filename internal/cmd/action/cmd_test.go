package action

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseArgs(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantName    string
		wantVersion string
		wantErr     bool
	}{
		{name: "two args", args: []string{"actions/checkout", "v4"}, wantName: "actions/checkout", wantVersion: "v4"},
		{name: "at syntax", args: []string{"actions/checkout@v3"}, wantName: "actions/checkout", wantVersion: "v3"},
		{name: "missing version", args: []string{"actions/checkout"}, wantErr: true},
		{name: "empty version", args: []string{"actions/checkout@"}, wantErr: true},
		{name: "empty name", args: []string{"@v3"}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			name, version, err := parseArgs(tc.args)
			if tc.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tc.wantName, name)
			require.Equal(t, tc.wantVersion, version)
		})
	}
}
