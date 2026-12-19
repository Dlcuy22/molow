package backend

import "github.com/dlcuy22/molow/internal/library"

func cacheKeyFor(ref string) string {
	kind, _, id, ok := library.ParseRemoteRef(ref)
	if ok {
		switch kind {
		case library.KindYTM:
			return id
		case library.KindNavidrome:
			return navidromeStableHash(ref)
		}
	}
	return ""
}

func downloadKeyFor(ref string) string {
	kind, _, id, ok := library.ParseRemoteRef(ref)
	if !ok {
		return ""
	}
	if kind == library.KindYTM && id != "" {
		return ytmRefPrefix + id
	}
	if kind == library.KindNavidrome {
		return ref
	}
	return ""
}
