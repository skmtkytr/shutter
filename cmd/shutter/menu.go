package main

import "path/filepath"

func (a app) menuFolder(video bool) (string, error) {
	root, err := a.openShare()
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	name := a.cfg.Import.Photos
	if video {
		name = a.cfg.Import.Videos
	}
	path := filepath.Join(a.cfg.NAS.Mountpoint, name)
	if err = cleanPath(path); err != nil {
		return "", err
	}
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	return path, a.inspect(f)
}
