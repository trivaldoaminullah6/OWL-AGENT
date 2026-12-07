package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	toolOutHead      = 8 * 1024
	toolOutTail      = 8 * 1024
	maxToolArgsBytes = 4 * 1024
	maxDiffHunkBytes = 32 * 1024
)

func cutValidUTF8(s string) string {
	for len(s) > 0 && !utf8.ValidString(s) {
		_, size := utf8.DecodeLastRuneInString(s)
		if size <= 0 || size > len(s) {
			s = s[:len(s)-1]
			continue
		}
		if r, _ := utf8.DecodeLastRuneInString(s); r == utf8.RuneError {
			s = s[:len(s)-1]
		} else {
			break
		}
	}
	return s
}

func cutValidUTF8Start(s string) string {
	for len(s) > 0 {
		r, _ := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError {
			s = s[1:]
			continue
		}
		break
	}
	return s
}

func clampOutput(s string) string {
	if len(s) <= toolOutHead+toolOutTail {
		return s
	}
	head := cutValidUTF8(s[:toolOutHead])
	tail := cutValidUTF8Start(s[len(s)-toolOutTail:])
	omitted := strings.Count(s[len(head):len(s)-len(tail)], "\n")
	return head + fmt.Sprintf("\n… [%d baris dipotong] …\n", omitted) + tail
}

func clampArgs(s string) string {
	if len(s) <= maxToolArgsBytes {
		return s
	}
	return cutValidUTF8(s[:maxToolArgsBytes]) + "… [dipotong]"
}

func clampDiffHunk(s string) string {
	if len(s) <= maxDiffHunkBytes {
		return s
	}
	prefix := s[:maxDiffHunkBytes]
	cut := strings.LastIndex(prefix, "\n@@")
	if cut <= 0 {
		cut = strings.LastIndexByte(prefix, '\n')
	}
	var head string
	if cut > 0 {
		head = cutValidUTF8(s[:cut])
	} else {
		head = cutValidUTF8(prefix)
	}
	omitted := strings.Count(s[len(head):], "\n")
	return head + fmt.Sprintf("\n… [%d baris diff dipotong] …", omitted)
}
