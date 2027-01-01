//go:build cgo

package main

/*
#include <sys/attr.h>
#include <sys/vnode.h>
#include <unistd.h>

// getattrlistbulk returns 4-byte aligned records in attribute bitmap order.
#pragma pack(push,4)
typedef struct {
    uint32_t len;
    attribute_set_t returned;
    attrreference_t name;
    fsobj_type_t type;
    struct timespec modified, changed;
    uint64_t ino;
    uint32_t links;
    off_t size;
} file_entry;
#pragma pack(pop)

static int readEntries(int fd, void *buf, size_t size){
    struct attrlist a = {
        .bitmapcount = ATTR_BIT_MAP_COUNT,
        .commonattr = ATTR_BULK_REQUIRED | ATTR_CMN_OBJTYPE | ATTR_CMN_MODTIME | ATTR_CMN_CHGTIME | ATTR_CMN_FILEID,
        .fileattr = ATTR_FILE_LINKCOUNT | ATTR_FILE_DATALENGTH,
    };
    return getattrlistbulk(fd, &a, buf, size, FSOPT_PACK_INVAL_ATTRS);
}

static int regular(file_entry *e, uint64_t *values) {
    attrgroup_t need = ATTR_CMN_NAME | ATTR_CMN_OBJTYPE | ATTR_CMN_MODTIME | ATTR_CMN_CHGTIME | ATTR_CMN_FILEID;
    attrgroup_t file = ATTR_FILE_LINKCOUNT | ATTR_FILE_DATALENGTH;
    values[0] = e->size;
    values[1] = (uint64_t)e->modified.tv_sec * 1000000000 + e->modified.tv_nsec;
    values[2] = (uint64_t)e->changed.tv_sec * 1000000000 + e->changed.tv_nsec;
    values[3] = e->ino;
    return (e->returned.commonattr & need) == need && (e->returned.fileattr & file) == file && e->type == VREG && e->links == 1;
}
*/
import "C"

import (
	"os"
	"unsafe"
)

// A nil map requests per-file checks on filesystems without bulk attributes.
func folderStamps(dir *os.Root) map[string]stamp {
	f, err := dir.Open(".")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 128<<10)
	out := make(map[string]stamp)
	for {
		count := int(C.readEntries(C.int(f.Fd()), unsafe.Pointer(&buf[0]), C.size_t(len(buf))))
		if count < 0 {
			return nil
		}
		if count == 0 {
			return out
		}
		rest := buf
		for range count {
			if len(rest) < C.sizeof_file_entry {
				return nil
			}
			e := (*C.file_entry)(unsafe.Pointer(&rest[0]))
			n := int(e.len)
			if n < C.sizeof_file_entry || n > len(rest) {
				return nil
			}
			row := rest[:n]
			rest = rest[n:]
			var v [4]C.uint64_t
			if C.regular(e, &v[0]) == 0 {
				continue
			}
			off := int(unsafe.Offsetof(e.name)) + int(e.name.attr_dataoffset)
			end := off + int(e.name.attr_length)
			if off < C.sizeof_file_entry || end <= off+1 || end > n || row[end-1] != 0 {
				return nil
			}
			name := string(row[off : end-1])
			if _, ok := out[name]; ok {
				return nil
			}
			out[name] = stamp{Size: int64(v[0]), MtimeNS: int64(v[1]), CtimeNS: int64(v[2]), Inode: uint64(v[3])}
		}
	}
}
