package logtidy

import (
	"encoding/binary"
	"os"
)

// HeadSize is how much of the start of a log identifies it.
const HeadSize = 256

// Origin says which log a shortened copy was made from. The console remembers a
// place in a log by its offset and by how the log began. The copy begins
// somewhere else, so without this a page that follows the log would start over.
type Origin struct {
	Head []byte // the first HeadSize bytes of that log
	Cut  int64  // the offset in it where the copy begins
}

// originName is an attribute of the file and not a line in it: the copy holds
// what the programs wrote and nothing else.
const originName = "user.redgres.origin"

func writeOrigin(f *os.File, o Origin) error {
	return setAttribute(f, originName, append(binary.BigEndian.AppendUint64(nil, uint64(o.Cut)), o.Head...))
}

// ReadOrigin returns the origin of a copy. Whoever owns the file can write
// another one into it, which only leads to another place in the same file.
func ReadOrigin(f *os.File) (Origin, bool) {
	raw := make([]byte, 8+HeadSize)
	n, err := attribute(f, originName, raw)
	if err != nil || n != len(raw) {
		return Origin{}, false
	}
	o := Origin{Head: raw[8:], Cut: int64(binary.BigEndian.Uint64(raw))}
	return o, o.Cut > 0
}
