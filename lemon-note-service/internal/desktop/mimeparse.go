package desktop

import "mime"

func mimeParse(v string) (string, map[string]string, error) { return mime.ParseMediaType(v) }
