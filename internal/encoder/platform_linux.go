package encoder

import "os"

func stageFont(source, dest string) error { return os.Symlink(source, dest) }
