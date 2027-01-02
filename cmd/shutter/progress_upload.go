package main

import "path/filepath"

func (p progress) writeUpload(dir string) error {
	return writeJSON(filepath.Join(dir, "upload.json"), p)
}

func readUpload(dir, stageDir string) progress {
	return readJobProgress(filepath.Join(dir, "upload.json"), stageDir)
}
