package plugin

import (
	"bytes"
)

// wasmRoute maps an ASCII substring matched in ds_call request JSON to a static GuestResponse JSON payload.
type wasmRoute struct {
	needle   string
	response string
}

func appendULEB(buf *bytes.Buffer, v uint32) {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		if v != 0 {
			b |= 0x80
		}
		buf.WriteByte(b)
		if v == 0 {
			break
		}
	}
}

func appendSLEB(buf *bytes.Buffer, v int32) {
	for {
		b := byte(v & 0x7f)
		v >>= 7
		done := (v == 0 && (b&0x40) == 0) || (v == -1 && (b&0x40) != 0)
		if !done {
			b |= 0x80
		}
		buf.WriteByte(b)
		if done {
			break
		}
	}
}

func appendSection(out *bytes.Buffer, id byte, content []byte) {
	out.WriteByte(id)
	appendULEB(out, uint32(len(content)))
	out.Write(content)
}

func appendName(buf *bytes.Buffer, s string) {
	appendULEB(buf, uint32(len(s)))
	buf.WriteString(s)
}

// buildDispatchWasm constructs a zero-import Core Wasm 1.0 module exporting memory, ds_alloc, and ds_call.
func buildDispatchWasm(routes []wasmRoute, fallbackResp string, includeDealloc bool) []byte {
	//memory layout:
	//  0x0100..0x0104: bump heap pointer (starts at 0x8000)
	//  0x0400..: static strings (needles + responses)
	var dataBuf bytes.Buffer
	offset := uint32(0x0400)

	type placedRoute struct {
		needlePtr, needleLen uint32
		respPtr, respLen     uint32
	}
	placed := make([]placedRoute, 0, len(routes))
	for _, r := range routes {
		np := offset + uint32(dataBuf.Len())
		dataBuf.WriteString(r.needle)
		rp := offset + uint32(dataBuf.Len())
		dataBuf.WriteString(r.response)
		placed = append(placed, placedRoute{
			needlePtr: np,
			needleLen: uint32(len(r.needle)),
			respPtr:   rp,
			respLen:   uint32(len(r.response)),
		})
	}
	fbPtr := offset + uint32(dataBuf.Len())
	dataBuf.WriteString(fallbackResp)
	fbLen := uint32(len(fallbackResp))

	//Type section:
	// 0: (i32) -> i32  (ds_alloc)
	// 1: (i32, i32) -> i64 (ds_call)
	// 2: (i32, i32) -> () (ds_dealloc)
	var typeSec bytes.Buffer
	typeCount := uint32(2)
	if includeDealloc {
		typeCount = 3
	}
	appendULEB(&typeSec, typeCount)
	typeSec.Write([]byte{0x60, 1, 0x7f, 1, 0x7f})
	typeSec.Write([]byte{0x60, 2, 0x7f, 0x7f, 1, 0x7e})
	if includeDealloc {
		typeSec.Write([]byte{0x60, 2, 0x7f, 0x7f, 0})
	}

	//Function section
	var funcSec bytes.Buffer
	if includeDealloc {
		appendULEB(&funcSec, 3)
		appendULEB(&funcSec, 0)
		appendULEB(&funcSec, 1)
		appendULEB(&funcSec, 2)
	} else {
		appendULEB(&funcSec, 2)
		appendULEB(&funcSec, 0)
		appendULEB(&funcSec, 1)
	}

	//Memory section: 1 memory, min 4 pages (256 KiB)
	var memSec bytes.Buffer
	appendULEB(&memSec, 1)
	memSec.WriteByte(0x00)
	appendULEB(&memSec, 4)

	//Export section: memory, ds_alloc (0), ds_call (1), optional ds_dealloc (2)
	var expSec bytes.Buffer
	expCount := uint32(3)
	if includeDealloc {
		expCount = 4
	}
	appendULEB(&expSec, expCount)
	appendName(&expSec, "memory")
	expSec.WriteByte(0x02)
	appendULEB(&expSec, 0)
	appendName(&expSec, "ds_alloc")
	expSec.WriteByte(0x00)
	appendULEB(&expSec, 0)
	appendName(&expSec, "ds_call")
	expSec.WriteByte(0x00)
	appendULEB(&expSec, 1)
	if includeDealloc {
		appendName(&expSec, "ds_dealloc")
		expSec.WriteByte(0x00)
		appendULEB(&expSec, 2)
	}

	//Code 0: ds_alloc(size: i32) -> i32
	//Uses bump pointer at address 0x0100 initialized to 0x8000.
	var allocBody bytes.Buffer
	appendULEB(&allocBody, 1)
	appendULEB(&allocBody, 1)
	allocBody.WriteByte(0x7f) // local 1: cur ptr
	//if mem[0x100] == 0 -> store 0x8000
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.Write([]byte{0x28, 0x02, 0x00}) // i32.load
	allocBody.WriteByte(0x45)                 // i32.eqz
	allocBody.Write([]byte{0x04, 0x40})       // if
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x8000)
	allocBody.Write([]byte{0x36, 0x02, 0x00}) // i32.store
	allocBody.WriteByte(0x0b)                 // end if
	//local 1 = mem[0x100]
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.Write([]byte{0x28, 0x02, 0x00})
	allocBody.Write([]byte{0x21, 0x01}) // local.set 1
	//mem[0x100] = local 1 + size
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.Write([]byte{0x20, 0x01}) // local.get 1
	allocBody.Write([]byte{0x20, 0x00}) // local.get 0 (size)
	allocBody.WriteByte(0x6a)           // i32.add
	allocBody.Write([]byte{0x36, 0x02, 0x00})
	allocBody.Write([]byte{0x20, 0x01}) // return local 1
	allocBody.WriteByte(0x0b)

	//Code 1: ds_call(reqPtr: i32, reqLen: i32) -> i64
	//Locals: 2:i (i32), 3:j (i32), 4:matched (i32)
	var callBody bytes.Buffer
	appendULEB(&callBody, 1)
	appendULEB(&callBody, 3)
	callBody.WriteByte(0x7f)

	for _, pr := range placed {
		//if reqLen >= needleLen
		callBody.Write([]byte{0x20, 0x01}) // reqLen
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, int32(pr.needleLen))
		callBody.WriteByte(0x4f) // i32.ge_u
		callBody.Write([]byte{0x04, 0x40})
		//i = 0
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, 0)
		callBody.Write([]byte{0x21, 0x02})
		//outer loop: while i <= reqLen - needleLen
		callBody.Write([]byte{0x02, 0x40}) // block
		callBody.Write([]byte{0x03, 0x40}) // loop
		callBody.Write([]byte{0x20, 0x02}) // i
		callBody.Write([]byte{0x20, 0x01}) // reqLen
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, int32(pr.needleLen))
		callBody.WriteByte(0x6b)           // i32.sub
		callBody.WriteByte(0x4b)           // i32.gt_u
		callBody.Write([]byte{0x0d, 0x01}) // br_if block

		//matched = 1, j = 0
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, 1)
		callBody.Write([]byte{0x21, 0x04})
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, 0)
		callBody.Write([]byte{0x21, 0x03})

		//inner loop
		callBody.Write([]byte{0x02, 0x40})
		callBody.Write([]byte{0x03, 0x40})
		callBody.Write([]byte{0x20, 0x03})
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, int32(pr.needleLen))
		callBody.WriteByte(0x4f) // j >= needleLen
		callBody.Write([]byte{0x0d, 0x01})
		//compare req[i+j] != needle[j]
		callBody.Write([]byte{0x20, 0x00})
		callBody.Write([]byte{0x20, 0x02})
		callBody.WriteByte(0x6a)
		callBody.Write([]byte{0x20, 0x03})
		callBody.WriteByte(0x6a)
		callBody.Write([]byte{0x2d, 0x00, 0x00}) // i32.load8_u
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, int32(pr.needlePtr))
		callBody.Write([]byte{0x20, 0x03})
		callBody.WriteByte(0x6a)
		callBody.Write([]byte{0x2d, 0x00, 0x00})
		callBody.WriteByte(0x47) // i32.ne
		callBody.Write([]byte{0x04, 0x40})
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, 0)
		callBody.Write([]byte{0x21, 0x04}) // matched = 0
		callBody.Write([]byte{0x0c, 0x02}) // br inner block
		callBody.WriteByte(0x0b)           // end if
		//j++
		callBody.Write([]byte{0x20, 0x03})
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, 1)
		callBody.WriteByte(0x6a)
		callBody.Write([]byte{0x21, 0x03})
		callBody.Write([]byte{0x0c, 0x00})
		callBody.WriteByte(0x0b) // end inner loop
		callBody.WriteByte(0x0b) // end inner block

		//if matched == 1 -> return packed (respPtr << 32) | respLen
		callBody.Write([]byte{0x20, 0x04})
		callBody.Write([]byte{0x04, 0x40})
		emitReturnPacked(&callBody, pr.respPtr, pr.respLen)
		callBody.WriteByte(0x0b)

		//i++
		callBody.Write([]byte{0x20, 0x02})
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, 1)
		callBody.WriteByte(0x6a)
		callBody.Write([]byte{0x21, 0x02})
		callBody.Write([]byte{0x0c, 0x00})
		callBody.WriteByte(0x0b) // end outer loop
		callBody.WriteByte(0x0b) // end outer block
		callBody.WriteByte(0x0b) // end if reqLen >= needleLen
	}

	emitReturnPacked(&callBody, fbPtr, fbLen)
	callBody.WriteByte(0x0b) // end ds_call

	var codeSec bytes.Buffer
	appendULEB(&codeSec, funcCountFromDealloc(includeDealloc))
	appendULEB(&codeSec, uint32(allocBody.Len()))
	codeSec.Write(allocBody.Bytes())
	appendULEB(&codeSec, uint32(callBody.Len()))
	codeSec.Write(callBody.Bytes())
	if includeDealloc {
		//ds_dealloc no-op
		deallocBody := []byte{0x00, 0x0b}
		appendULEB(&codeSec, uint32(len(deallocBody)))
		codeSec.Write(deallocBody)
	}

	//Data section: 1 active segment at memory 0, offset 0x0400
	var dataSec bytes.Buffer
	appendULEB(&dataSec, 1)
	dataSec.WriteByte(0x00)
	dataSec.WriteByte(0x41)
	appendSLEB(&dataSec, int32(offset))
	dataSec.WriteByte(0x0b)
	appendULEB(&dataSec, uint32(dataBuf.Len()))
	dataSec.Write(dataBuf.Bytes())

	var out bytes.Buffer
	out.Write([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00})
	appendSection(&out, 1, typeSec.Bytes())
	appendSection(&out, 3, funcSec.Bytes())
	appendSection(&out, 5, memSec.Bytes())
	appendSection(&out, 7, expSec.Bytes())
	appendSection(&out, 10, codeSec.Bytes())
	appendSection(&out, 11, dataSec.Bytes())
	return out.Bytes()
}

func funcCountFromDealloc(includeDealloc bool) uint32 {
	if includeDealloc {
		return 3
	}
	return 2
}

func emitReturnPacked(buf *bytes.Buffer, ptr, length uint32) {
	packed := int64((uint64(ptr) << 32) | uint64(length))
	buf.WriteByte(0x42) // i64.const
	for {
		b := byte(packed & 0x7f)
		packed >>= 7
		done := (packed == 0 && (b&0x40) == 0) || (packed == -1 && (b&0x40) != 0)
		if !done {
			b |= 0x80
		}
		buf.WriteByte(b)
		if done {
			break
		}
	}
	buf.WriteByte(0x0f) // return
}

// buildHostCallingWasm constructs a module that returns static manifest for "manifest", ok for init/handshake,
// and otherwise invokes host_call(hostReqJSON) -> ds_alloc(len) -> host_read_response -> wraps in {"ok":true,"result":<resp>}.
func buildHostCallingWasm(manifestResp, hostReqJSON string) []byte {
	var dataBuf bytes.Buffer
	base := uint32(0x0400)

	needle := `"manifest"`
	needlePtr := base + uint32(dataBuf.Len())
	dataBuf.WriteString(needle)

	manPtr := base + uint32(dataBuf.Len())
	dataBuf.WriteString(manifestResp)

	actionNeedle := `"action"`
	actionNeedlePtr := base + uint32(dataBuf.Len())
	dataBuf.WriteString(actionNeedle)

	okResp := `{"ok":true}`
	okRespPtr := base + uint32(dataBuf.Len())
	dataBuf.WriteString(okResp)

	hostReqPtr := base + uint32(dataBuf.Len())
	dataBuf.WriteString(hostReqJSON)

	prefix := `{"ok":true,"result":{"host_resp":`
	prefixPtr := base + uint32(dataBuf.Len())
	dataBuf.WriteString(prefix)

	suffix := `}}`
	dataBuf.WriteString(suffix)

	//Type section:
	// 0: (i32, i32) -> i32  (host_call, host_read_response)
	// 1: (i32) -> i32       (ds_alloc)
	// 2: (i32, i32) -> i64  (ds_call)
	var typeSec bytes.Buffer
	appendULEB(&typeSec, 3)
	typeSec.Write([]byte{0x60, 2, 0x7f, 0x7f, 1, 0x7f})
	typeSec.Write([]byte{0x60, 1, 0x7f, 1, 0x7f})
	typeSec.Write([]byte{0x60, 2, 0x7f, 0x7f, 1, 0x7e})

	//Import section: deploystackr_v1.host_call (func 0), deploystackr_v1.host_read_response (func 1)
	var impSec bytes.Buffer
	appendULEB(&impSec, 2)
	appendName(&impSec, HostModuleName)
	appendName(&impSec, "host_call")
	impSec.WriteByte(0x00)
	appendULEB(&impSec, 0)
	appendName(&impSec, HostModuleName)
	appendName(&impSec, "host_read_response")
	impSec.WriteByte(0x00)
	appendULEB(&impSec, 0)

	//Func section: func 2 = ds_alloc (type 1), func 3 = ds_call (type 2)
	var funcSec bytes.Buffer
	appendULEB(&funcSec, 2)
	appendULEB(&funcSec, 1)
	appendULEB(&funcSec, 2)

	var memSec bytes.Buffer
	appendULEB(&memSec, 1)
	memSec.WriteByte(0x00)
	appendULEB(&memSec, 4)

	var expSec bytes.Buffer
	appendULEB(&expSec, 3)
	appendName(&expSec, "memory")
	expSec.WriteByte(0x02)
	appendULEB(&expSec, 0)
	appendName(&expSec, "ds_alloc")
	expSec.WriteByte(0x00)
	appendULEB(&expSec, 2)
	appendName(&expSec, "ds_call")
	expSec.WriteByte(0x00)
	appendULEB(&expSec, 3)

	//ds_alloc (func 2)
	var allocBody bytes.Buffer
	appendULEB(&allocBody, 1)
	appendULEB(&allocBody, 1)
	allocBody.WriteByte(0x7f)
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.Write([]byte{0x28, 0x02, 0x00, 0x45, 0x04, 0x40})
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x8000)
	allocBody.Write([]byte{0x36, 0x02, 0x00, 0x0b})
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.Write([]byte{0x28, 0x02, 0x00, 0x21, 0x01})
	allocBody.WriteByte(0x41)
	appendSLEB(&allocBody, 0x0100)
	allocBody.Write([]byte{0x20, 0x01, 0x20, 0x00, 0x6a, 0x36, 0x02, 0x00})
	allocBody.Write([]byte{0x20, 0x01, 0x0b})

	//ds_call (func 3):
	//locals: 2:i, 3:j, 4:matched, 5:hostLen, 6:hostBuf, 7:outBuf, 8:outLen
	var callBody bytes.Buffer
	appendULEB(&callBody, 1)
	appendULEB(&callBody, 7)
	callBody.WriteByte(0x7f)

	//check if req contains "manifest"
	callBody.Write([]byte{0x20, 0x01})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(needle)))
	callBody.WriteByte(0x4f)
	callBody.Write([]byte{0x04, 0x40})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, 0)
	callBody.Write([]byte{0x21, 0x02})
	callBody.Write([]byte{0x02, 0x40, 0x03, 0x40})
	callBody.Write([]byte{0x20, 0x02, 0x20, 0x01})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(needle)))
	callBody.Write([]byte{0x6b, 0x4b, 0x0d, 0x01})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, 1)
	callBody.Write([]byte{0x21, 0x04})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, 0)
	callBody.Write([]byte{0x21, 0x03})
	callBody.Write([]byte{0x02, 0x40, 0x03, 0x40})
	callBody.Write([]byte{0x20, 0x03})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(needle)))
	callBody.Write([]byte{0x4f, 0x0d, 0x01})
	callBody.Write([]byte{0x20, 0x00, 0x20, 0x02, 0x6a, 0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(needlePtr))
	callBody.Write([]byte{0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00, 0x47, 0x04, 0x40})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, 0)
	callBody.Write([]byte{0x21, 0x04, 0x0c, 0x02, 0x0b})
	callBody.Write([]byte{0x20, 0x03, 0x41, 0x01, 0x6a, 0x21, 0x03, 0x0c, 0x00, 0x0b, 0x0b})
	callBody.Write([]byte{0x20, 0x04, 0x04, 0x40})
	emitReturnPacked(&callBody, manPtr, uint32(len(manifestResp)))
	callBody.Write([]byte{0x0b})
	callBody.Write([]byte{0x20, 0x02, 0x41, 0x01, 0x6a, 0x21, 0x02, 0x0c, 0x00, 0x0b, 0x0b, 0x0b})

	//only call host_call on "action"; return {"ok":true} for handshake/init
	emitMatchReturn(&callBody, actionNeedlePtr, uint32(len(actionNeedle)), true)
	emitReturnPacked(&callBody, okRespPtr, uint32(len(okResp)))
	callBody.WriteByte(0x0b)

	//Call host_call(hostReqPtr, len(hostReqJSON)) -> local 5
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(hostReqPtr))
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(hostReqJSON)))
	callBody.Write([]byte{0x10, 0x00, 0x21, 0x05}) // call func 0, set local 5

	//hostBuf (local 6) = ds_alloc(local 5)
	callBody.Write([]byte{0x20, 0x05, 0x10, 0x02, 0x21, 0x06})
	//host_read_response(hostBuf, hostLen)
	callBody.Write([]byte{0x20, 0x06, 0x20, 0x05, 0x10, 0x01, 0x1a})

	//outLen (local 8) = len(prefix) + hostLen + len(suffix)
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(prefix)+len(suffix)))
	callBody.Write([]byte{0x20, 0x05, 0x6a, 0x21, 0x08})
	//outBuf (local 7) = ds_alloc(outLen)
	callBody.Write([]byte{0x20, 0x08, 0x10, 0x02, 0x21, 0x07})

	//copy prefix
	emitMemCopyLoop(&callBody, prefixPtr, 0, uint32(len(prefix)), 0x07, 0, 0x02)
	//copy hostBuf -> outBuf + len(prefix)
	emitDynMemCopyLoop(&callBody, 0x06, 0x05, 0x07, uint32(len(prefix)), 0x02)
	//copy suffix ("}}")
	callBody.Write([]byte{0x20, 0x07})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(prefix)))
	callBody.Write([]byte{0x6a, 0x20, 0x05, 0x6a})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(byte('}')))
	callBody.Write([]byte{0x3a, 0x00, 0x00}) // i32.store8
	callBody.Write([]byte{0x20, 0x07})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(prefix)+1))
	callBody.Write([]byte{0x6a, 0x20, 0x05, 0x6a})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(byte('}')))
	callBody.Write([]byte{0x3a, 0x00, 0x00}) // i32.store8

	//return (i64(outBuf) << 32) | i64(outLen)
	callBody.Write([]byte{0x20, 0x07, 0xad, 0x42, 32, 0x86, 0x20, 0x08, 0xad, 0x84, 0x0b})

	var codeSec bytes.Buffer
	appendULEB(&codeSec, 2)
	appendULEB(&codeSec, uint32(allocBody.Len()))
	codeSec.Write(allocBody.Bytes())
	appendULEB(&codeSec, uint32(callBody.Len()))
	codeSec.Write(callBody.Bytes())

	var dataSec bytes.Buffer
	appendULEB(&dataSec, 1)
	dataSec.WriteByte(0x00)
	dataSec.WriteByte(0x41)
	appendSLEB(&dataSec, int32(base))
	dataSec.WriteByte(0x0b)
	appendULEB(&dataSec, uint32(dataBuf.Len()))
	dataSec.Write(dataBuf.Bytes())

	var out bytes.Buffer
	out.Write([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00})
	appendSection(&out, 1, typeSec.Bytes())
	appendSection(&out, 2, impSec.Bytes())
	appendSection(&out, 3, funcSec.Bytes())
	appendSection(&out, 5, memSec.Bytes())
	appendSection(&out, 7, expSec.Bytes())
	appendSection(&out, 10, codeSec.Bytes())
	appendSection(&out, 11, dataSec.Bytes())
	return out.Bytes()
}

func emitMemCopyLoop(buf *bytes.Buffer, srcPtr, dstOffset, length uint32, dstBaseLocal, _ uint32, idxLocal byte) {
	buf.Write([]byte{0x41, 0x00, 0x21, idxLocal})
	buf.Write([]byte{0x02, 0x40, 0x03, 0x40})
	buf.Write([]byte{0x20, idxLocal})
	buf.WriteByte(0x41)
	appendSLEB(buf, int32(length))
	buf.Write([]byte{0x4f, 0x0d, 0x01})
	//dst[dstBaseLocal + dstOffset + idx] = src[srcPtr + idx]
	buf.Write([]byte{0x20, byte(dstBaseLocal)})
	buf.WriteByte(0x41)
	appendSLEB(buf, int32(dstOffset))
	buf.Write([]byte{0x6a, 0x20, idxLocal, 0x6a})
	buf.WriteByte(0x41)
	appendSLEB(buf, int32(srcPtr))
	buf.Write([]byte{0x20, idxLocal, 0x6a, 0x2d, 0x00, 0x00, 0x3a, 0x00, 0x00})
	buf.Write([]byte{0x20, idxLocal, 0x41, 0x01, 0x6a, 0x21, idxLocal, 0x0c, 0x00, 0x0b, 0x0b})
}

func emitDynMemCopyLoop(buf *bytes.Buffer, srcBaseLocal, lenLocal, dstBaseLocal byte, dstOffset uint32, idxLocal byte) {
	buf.Write([]byte{0x41, 0x00, 0x21, idxLocal})
	buf.Write([]byte{0x02, 0x40, 0x03, 0x40})
	buf.Write([]byte{0x20, idxLocal, 0x20, lenLocal, 0x4f, 0x0d, 0x01})
	buf.Write([]byte{0x20, dstBaseLocal})
	buf.WriteByte(0x41)
	appendSLEB(buf, int32(dstOffset))
	buf.Write([]byte{0x6a, 0x20, idxLocal, 0x6a})
	buf.Write([]byte{0x20, srcBaseLocal, 0x20, idxLocal, 0x6a, 0x2d, 0x00, 0x00, 0x3a, 0x00, 0x00})
	buf.Write([]byte{0x20, idxLocal, 0x41, 0x01, 0x6a, 0x21, idxLocal, 0x0c, 0x00, 0x0b, 0x0b})
}

// buildFaultWasm builds a Wasm module where manifest/init/handshake succeed, and "action" runs faultKind ("loop" | "oom" | "trap").
func buildFaultWasm(manifestResp, faultKind string) []byte {
	var dataBuf bytes.Buffer
	base := uint32(0x0400)
	needle := `"manifest"`
	needlePtr := base + uint32(dataBuf.Len())
	dataBuf.WriteString(needle)
	manPtr := base + uint32(dataBuf.Len())
	dataBuf.WriteString(manifestResp)
	actionNeedle := `"action"`
	actionNeedlePtr := base + uint32(dataBuf.Len())
	dataBuf.WriteString(actionNeedle)
	okResp := `{"ok":true}`
	okRespPtr := base + uint32(dataBuf.Len())
	dataBuf.WriteString(okResp)

	var typeSec bytes.Buffer
	appendULEB(&typeSec, 2)
	typeSec.Write([]byte{0x60, 1, 0x7f, 1, 0x7f})
	typeSec.Write([]byte{0x60, 2, 0x7f, 0x7f, 1, 0x7e})

	var funcSec bytes.Buffer
	appendULEB(&funcSec, 2)
	appendULEB(&funcSec, 0)
	appendULEB(&funcSec, 1)

	var memSec bytes.Buffer
	appendULEB(&memSec, 1)
	memSec.WriteByte(0x00)
	appendULEB(&memSec, 4)

	var expSec bytes.Buffer
	appendULEB(&expSec, 3)
	appendName(&expSec, "memory")
	expSec.WriteByte(0x02)
	appendULEB(&expSec, 0)
	appendName(&expSec, "ds_alloc")
	expSec.WriteByte(0x00)
	appendULEB(&expSec, 0)
	appendName(&expSec, "ds_call")
	expSec.WriteByte(0x00)
	appendULEB(&expSec, 1)

	var allocBody bytes.Buffer
	allocBody.Write([]byte{0x00, 0x41})
	appendSLEB(&allocBody, 0x8000)
	allocBody.WriteByte(0x0b)

	var callBody bytes.Buffer
	appendULEB(&callBody, 1)
	appendULEB(&callBody, 3)
	callBody.WriteByte(0x7f)

	//manifest match
	callBody.Write([]byte{0x20, 0x01})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(needle)))
	callBody.Write([]byte{0x4f, 0x04, 0x40})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, 0)
	callBody.Write([]byte{0x21, 0x02, 0x02, 0x40, 0x03, 0x40, 0x20, 0x02, 0x20, 0x01})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(needle)))
	callBody.Write([]byte{0x6b, 0x4b, 0x0d, 0x01, 0x41, 0x01, 0x21, 0x04, 0x41, 0x00, 0x21, 0x03, 0x02, 0x40, 0x03, 0x40, 0x20, 0x03})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(len(needle)))
	callBody.Write([]byte{0x4f, 0x0d, 0x01, 0x20, 0x00, 0x20, 0x02, 0x6a, 0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00})
	callBody.WriteByte(0x41)
	appendSLEB(&callBody, int32(needlePtr))
	callBody.Write([]byte{0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00, 0x47, 0x04, 0x40, 0x41, 0x00, 0x21, 0x04, 0x0c, 0x02, 0x0b})
	callBody.Write([]byte{0x20, 0x03, 0x41, 0x01, 0x6a, 0x21, 0x03, 0x0c, 0x00, 0x0b, 0x0b})
	callBody.Write([]byte{0x20, 0x04, 0x04, 0x40})
	emitReturnPacked(&callBody, manPtr, uint32(len(manifestResp)))
	callBody.Write([]byte{0x0b, 0x20, 0x02, 0x41, 0x01, 0x6a, 0x21, 0x02, 0x0c, 0x00, 0x0b, 0x0b, 0x0b})

	//only fault on "action"; return {"ok":true} for handshake/init
	emitMatchReturn(&callBody, actionNeedlePtr, uint32(len(actionNeedle)), true)
	emitReturnPacked(&callBody, okRespPtr, uint32(len(okResp)))
	callBody.WriteByte(0x0b)

	switch faultKind {
	case "loop":
		callBody.Write([]byte{0x03, 0x40, 0x0c, 0x00, 0x0b})
	case "oom":
		//try growing memory by 5000 pages (~320MB), then write beyond limit to trigger trap
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, 5000)
		callBody.Write([]byte{0x40, 0x00, 0x1a}) // memory.grow 0; drop
		callBody.WriteByte(0x41)
		appendSLEB(&callBody, 500*65536)
		callBody.Write([]byte{0x41, 0x01, 0x36, 0x02, 0x00}) // out of bounds i32.store
	case "trap":
		callBody.WriteByte(0x00) // unreachable
	}
	callBody.Write([]byte{0x42, 0x00, 0x0b})

	var codeSec bytes.Buffer
	appendULEB(&codeSec, 2)
	appendULEB(&codeSec, uint32(allocBody.Len()))
	codeSec.Write(allocBody.Bytes())
	appendULEB(&codeSec, uint32(callBody.Len()))
	codeSec.Write(callBody.Bytes())

	var dataSec bytes.Buffer
	appendULEB(&dataSec, 1)
	dataSec.WriteByte(0x00)
	dataSec.WriteByte(0x41)
	appendSLEB(&dataSec, int32(base))
	dataSec.WriteByte(0x0b)
	appendULEB(&dataSec, uint32(dataBuf.Len()))
	dataSec.Write(dataBuf.Bytes())

	var out bytes.Buffer
	out.Write([]byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00})
	appendSection(&out, 1, typeSec.Bytes())
	appendSection(&out, 3, funcSec.Bytes())
	appendSection(&out, 5, memSec.Bytes())
	appendSection(&out, 7, expSec.Bytes())
	appendSection(&out, 10, codeSec.Bytes())
	appendSection(&out, 11, dataSec.Bytes())
	return out.Bytes()
}

// emitMatchReturn emits an open `if` block that enters when req does NOT contain the needle (when invert is true).
// Locals 2 (i), 3 (j), 4 (matched) must exist. Caller must append `0x0b` (`end`) after the body.
func emitMatchReturn(buf *bytes.Buffer, needlePtr, needleLen uint32, invert bool) {
	//local 4 = 0 (not matched)
	buf.Write([]byte{0x41, 0x00, 0x21, 0x04})
	buf.Write([]byte{0x20, 0x01})
	buf.WriteByte(0x41)
	appendSLEB(buf, int32(needleLen))
	buf.Write([]byte{0x4f, 0x04, 0x40})
	buf.Write([]byte{0x41, 0x00, 0x21, 0x02})
	buf.Write([]byte{0x02, 0x40, 0x03, 0x40, 0x20, 0x02, 0x20, 0x01})
	buf.WriteByte(0x41)
	appendSLEB(buf, int32(needleLen))
	buf.Write([]byte{0x6b, 0x4b, 0x0d, 0x01})
	//matched = 1, j = 0
	buf.Write([]byte{0x41, 0x01, 0x21, 0x04, 0x41, 0x00, 0x21, 0x03})
	buf.Write([]byte{0x02, 0x40, 0x03, 0x40, 0x20, 0x03})
	buf.WriteByte(0x41)
	appendSLEB(buf, int32(needleLen))
	buf.Write([]byte{0x4f, 0x0d, 0x01, 0x20, 0x00, 0x20, 0x02, 0x6a, 0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00})
	buf.WriteByte(0x41)
	appendSLEB(buf, int32(needlePtr))
	buf.Write([]byte{0x20, 0x03, 0x6a, 0x2d, 0x00, 0x00, 0x47, 0x04, 0x40, 0x41, 0x00, 0x21, 0x04, 0x0c, 0x02, 0x0b})
	buf.Write([]byte{0x20, 0x03, 0x41, 0x01, 0x6a, 0x21, 0x03, 0x0c, 0x00, 0x0b, 0x0b})
	//if matched == 1 -> break out of outer block
	buf.Write([]byte{0x20, 0x04, 0x04, 0x40, 0x0c, 0x02, 0x0b})
	buf.Write([]byte{0x20, 0x02, 0x41, 0x01, 0x6a, 0x21, 0x02, 0x0c, 0x00, 0x0b, 0x0b, 0x0b})

	if invert {
		buf.Write([]byte{0x20, 0x04, 0x45, 0x04, 0x40}) // if matched == 0
	} else {
		buf.Write([]byte{0x20, 0x04, 0x04, 0x40}) // if matched != 0
	}
}
