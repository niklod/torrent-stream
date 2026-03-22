package transcode

import (
	"testing"

	"github.com/stretchr/testify/suite"
)

type TranscodeSuite struct {
	suite.Suite
}

func (s *TranscodeSuite) TestNeedsRemux() {
	cases := []struct {
		ext  string
		want bool
	}{
		{".mp4", true},
		{".m4v", true},
		{".mkv", false},
		{".avi", false},
		{".webm", false},
		{"", false},
	}
	for _, tc := range cases {
		s.Equal(tc.want, NeedsRemux(tc.ext), "ext=%s", tc.ext)
	}
}

func (s *TranscodeSuite) TestNeedsTranscode() {
	cases := []struct {
		ext  string
		want bool
	}{
		{".mkv", true},
		{".avi", true},
		{".mov", true},
		{".ts", true},
		{".mp4", false},
		{".webm", false},
		{"", false},
	}
	for _, tc := range cases {
		s.Equal(tc.want, NeedsTranscode(tc.ext), "ext=%s", tc.ext)
	}
}

func TestTranscodeSuite(t *testing.T) {
	suite.Run(t, new(TranscodeSuite))
}
