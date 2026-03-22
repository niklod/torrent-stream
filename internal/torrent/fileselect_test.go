package torrent

import (
	"testing"

	"github.com/stretchr/testify/suite"
)

type FileselectSuite struct {
	suite.Suite
}

func (s *FileselectSuite) TestIsVideoFile_KnownExtensions() {
	cases := []struct {
		path    string
		isVideo bool
	}{
		{"movie.mp4", true},
		{"movie.mkv", true},
		{"movie.avi", true},
		{"movie.webm", true},
		{"movie.mov", true},
		{"movie.m4v", true},
		{"movie.ts", true},
		{"movie.MP4", true},  // case-insensitive
		{"subtitle.srt", false},
		{"readme.txt", false},
		{"image.jpg", false},
		{"noextension", false},
	}

	for _, tc := range cases {
		s.Equal(tc.isVideo, IsVideoFile(tc.path), "path=%s", tc.path)
	}
}

func TestFileselectSuite(t *testing.T) {
	suite.Run(t, new(FileselectSuite))
}
