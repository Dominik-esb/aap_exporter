package filter

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilter(t *testing.T) {
	for _, tc := range []struct {
		include, exclude, name string
		want                   bool
	}{
		{"", "", "deploy", true},
		{".+", "", "deploy", true},
		{"deploy", "", "deploy_prod", false}, // anchored
		{"deploy.*", "", "deploy_prod", true},
		{"a|b", "", "xb", false},
		{"", "dev", "dev", false},
		{"", "dev", "devops", true},
		{"d.*", "dev", "dev", false}, // exclude wins
	} {
		f, err := New(tc.include, tc.exclude)
		require.NoError(t, err)
		assert.Equal(t, tc.want, f.Match(tc.name), "%+v", tc)
	}
	assert.True(t, Filter{}.Match("x"), "zero value matches everything")
	_, err := New("(", "")
	assert.Error(t, err)
	_, err = New("", "(")
	assert.Error(t, err)
}
