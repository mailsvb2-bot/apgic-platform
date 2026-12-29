package specialist

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var (
	ErrModerationCursorInvalid = errors.New("invalid moderation queue cursor")
	ErrModerationCursorStale   = errors.New("moderation queue anchor changed")
	moderationCursorPattern    = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}:[1-9][0-9]{0,18}$")
)

const ModerationPageSize = 50

type ModerationPage struct {
	Profiles   []Profile `json:"profiles"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

func ParseModerationCursor(raw string) (id string, micros int64, err error) {
	if raw == "" {
		return "", 0, nil
	}
	if !moderationCursorPattern.MatchString(raw) {
		return "", 0, ErrModerationCursorInvalid
	}
	id, stamp, _ := strings.Cut(raw, ":")
	micros, err = strconv.ParseInt(stamp, 10, 64)
	if err != nil || micros <= 0 {
		return "", 0, ErrModerationCursorInvalid
	}
	return id, micros, nil
}
func ModerationCursor(id string, micros int64) string {
	return id + ":" + strconv.FormatInt(micros, 10)
}
