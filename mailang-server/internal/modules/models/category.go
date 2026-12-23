package models

import "strings"

const (
	CategoryChat  = "chat"
	CategoryImage = "image"
	CategoryVideo = "video"
)

func NormalizeCategory(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case CategoryImage:
		return CategoryImage
	case CategoryVideo:
		return CategoryVideo
	default:
		return CategoryChat
	}
}

func categoryOf(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return NormalizeCategory(v)
		}
	}
	return CategoryChat
}
