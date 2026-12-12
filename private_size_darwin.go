package main

import (
	"encoding/binary"
	"math"
	"syscall"
	"unsafe"
)

// Darwin getattrlistat(2) attributes from <sys/attr.h>. Using the directory
// descriptor avoids resolving the original absolute path a second time.
const (
	sysGetattrlistat     = 476
	attrReturned         = 0x80000000
	attrFileID           = 0x02000000
	attrPrivateSize      = 0x00000008
	attrCloneID          = 0x00000100
	attrCloneRefCount    = 0x00001000
	attrExtendedNoFollow = 0x20 | 0x01
)

type fileAttributes struct {
	privateBytes int64
	privateKnown bool
	cloneID      uint64
	cloneRefs    uint32
}

func readFileAttributes(dirFD uintptr, name string, inode uint64) fileAttributes {
	path, err := syscall.BytePtrFromString(name)
	if err != nil {
		return fileAttributes{}
	}
	request := struct {
		bitmapCount uint16
		reserved    uint16
		group       [5]uint32
	}{
		bitmapCount: 5,
		group:       [5]uint32{attrReturned | attrFileID, 0, 0, 0, attrPrivateSize | attrCloneID | attrCloneRefCount},
	}
	var buffer [52]byte
	_, _, errno := syscall.Syscall6(sysGetattrlistat, dirFD, uintptr(unsafe.Pointer(path)),
		uintptr(unsafe.Pointer(&request)), uintptr(unsafe.Pointer(&buffer)), uintptr(len(buffer)), attrExtendedNoFollow)
	if errno != 0 {
		return fileAttributes{}
	}
	return decodeFileAttributes(buffer[:], inode)
}

func decodeFileAttributes(buffer []byte, inode uint64) fileAttributes {
	// Length, returned bitmap, file ID, then the returned extended attributes
	// in bitmap order. The bitmap lets us distinguish missing values from zero.
	order := binary.LittleEndian
	length := int(order.Uint32(buffer[:4]))
	if length < 32 || length > len(buffer) || order.Uint32(buffer[4:8])&attrFileID == 0 ||
		order.Uint64(buffer[24:32]) != inode {
		return fileAttributes{}
	}
	flags := order.Uint32(buffer[20:24])
	offset := 32
	var result fileAttributes
	if flags&attrPrivateSize != 0 && length-offset >= 8 {
		size := order.Uint64(buffer[offset:])
		if size <= math.MaxInt64 {
			result.privateBytes, result.privateKnown = int64(size), true
		}
		offset += 8
	}
	if flags&attrCloneID != 0 && length-offset >= 8 {
		result.cloneID = order.Uint64(buffer[offset:])
		offset += 8
	}
	if flags&attrCloneRefCount != 0 && length-offset >= 4 {
		result.cloneRefs = order.Uint32(buffer[offset:])
	}
	return result
}
