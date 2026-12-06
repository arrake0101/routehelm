package vault

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

var (
	jsonRawMessageType = reflect.TypeOf(json.RawMessage(nil))
	jsonNumberType     = reflect.TypeOf(json.Number(""))
)

type structFieldScrub struct {
	index        int
	offset       uintptr
	kind         reflect.Kind
	sensitive    bool
	isJSONNumber bool
	info         *typeScrubInfo
}

type typeScrubInfo struct {
	needsScrub       bool
	isRawBytes       bool
	isJSONRaw        bool
	isJSONNum        bool
	allDirectStrings bool
	elemKind         reflect.Kind
	elemSize         uintptr
	elem             *typeScrubInfo
	fields           []structFieldScrub
}

var scrubTypeCache sync.Map

func getTypeScrubInfo(t reflect.Type) *typeScrubInfo {
	if cached, ok := scrubTypeCache.Load(t); ok {
		return cached.(*typeScrubInfo)
	}
	info := computeTypeScrubInfo(t, make(map[reflect.Type]*typeScrubInfo))
	actual, _ := scrubTypeCache.LoadOrStore(t, info)
	return actual.(*typeScrubInfo)
}

func computeTypeScrubInfo(t reflect.Type, visiting map[reflect.Type]*typeScrubInfo) *typeScrubInfo {
	if t == nil {
		return &typeScrubInfo{needsScrub: false}
	}
	if cached, ok := scrubTypeCache.Load(t); ok {
		return cached.(*typeScrubInfo)
	}
	if existing, ok := visiting[t]; ok {
		return existing
	}
	switch t.Kind() {
	case reflect.String:
		if t == jsonNumberType {
			return &typeScrubInfo{needsScrub: false, isJSONNum: true}
		}
		return &typeScrubInfo{needsScrub: true}
	case reflect.Interface:
		return &typeScrubInfo{needsScrub: true}
	case reflect.Slice:
		elemType := t.Elem()
		if elemType.Kind() == reflect.Uint8 {
			return &typeScrubInfo{
				needsScrub: true,
				isRawBytes: true,
				isJSONRaw:  t == jsonRawMessageType,
			}
		}
		info := &typeScrubInfo{
			needsScrub: true,
			elemKind:   elemType.Kind(),
			elemSize:   elemType.Size(),
		}
		visiting[t] = info
		elem := computeTypeScrubInfo(elemType, visiting)
		info.elem = elem
		info.needsScrub = elem.needsScrub
		return info
	case reflect.Pointer, reflect.Array:
		elemType := t.Elem()
		info := &typeScrubInfo{
			needsScrub: true,
			elemKind:   elemType.Kind(),
			elemSize:   elemType.Size(),
		}
		visiting[t] = info
		elem := computeTypeScrubInfo(elemType, visiting)
		info.elem = elem
		info.needsScrub = elem.needsScrub
		return info
	case reflect.Map:
		info := &typeScrubInfo{needsScrub: true}
		visiting[t] = info
		valInfo := computeTypeScrubInfo(t.Elem(), visiting)
		info.elem = valInfo
		info.needsScrub = valInfo.needsScrub
		return info
	case reflect.Struct:
		info := &typeScrubInfo{needsScrub: true}
		visiting[t] = info
		var fields []structFieldScrub
		allDirect := true
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			if !sf.IsExported() {
				continue
			}
			fInfo := computeTypeScrubInfo(sf.Type, visiting)
			if !fInfo.needsScrub {
				continue
			}
			jsonName := sf.Tag.Get("json")
			if comma := strings.IndexByte(jsonName, ','); comma >= 0 {
				jsonName = jsonName[:comma]
			}
			sensitive := isSensitiveFieldName(sf.Name) || (jsonName != "" && jsonName != "-" && isSensitiveFieldName(jsonName))
			isNum := sf.Type == jsonNumberType
			if sensitive || sf.Type.Kind() != reflect.String || isNum {
				allDirect = false
			}
			fields = append(fields, structFieldScrub{
				index:        i,
				offset:       sf.Offset,
				kind:         sf.Type.Kind(),
				sensitive:    sensitive,
				isJSONNumber: isNum,
				info:         fInfo,
			})
		}
		info.fields = fields
		info.needsScrub = len(fields) > 0
		info.allDirectStrings = len(fields) > 0 && allDirect
		return info
	default:
		return &typeScrubInfo{needsScrub: false}
	}
}

// ScrubAny recursively scrubs strings inside maps, slices, pointers, and structs using
// cached type metadata and copy-on-write semantics (zero heap allocations on clean values).
func (v *Vault) ScrubAny(val any, extra ...string) any {
	return v.scrubAnyMode(val, false, extra...)
}

// ScrubSourceAny recursively scrubs structured objects containing source files (such as FlowDetail
// and fileContents maps) using ScrubSourceCode instead of greedy key-value heuristics, and avoids
// treating file-path map keys (containing '/') as sensitive secret field names.
func (v *Vault) ScrubSourceAny(val any, extra ...string) any {
	return v.scrubAnyMode(val, true, extra...)
}

// ScrubJSON parses valid JSON (preserving exact numeric precision via json.Number), recursively
// scrubs string values via ScrubAny (and ScrubSourceCode for source-code fields like fileContents/rawYaml),
// and re-encodes valid JSON without corrupting JSON quotes or backslash escapes.
// Non-empty malformed non-JSON input safely falls back to ScrubText without panicking.
func (v *Vault) ScrubJSON(raw string, extra ...string) string {
	return v.scrubJSONWithSnap(raw, v.loadScrubSnapshot(), extra)
}

func (v *Vault) scrubJSONWithSnap(raw string, snap *scrubSnapshot, extra []string) string {
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var parsed any
	if err := dec.Decode(&parsed); err != nil {
		return v.scrubStringFast(raw, true, snap, extra)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return v.scrubStringFast(raw, true, snap, extra)
	}
	rv := reflect.ValueOf(parsed)
	if !rv.IsValid() {
		return raw
	}
	info := getTypeScrubInfo(rv.Type())
	if !info.needsScrub {
		return raw
	}
	scrubbedVal, changed := v.scrubAnyReflect(rv, info, false, snap, extra)
	if !changed {
		return raw
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(scrubbedVal.Interface()); err != nil {
		return v.scrubStringFast(raw, true, snap, extra)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

func (v *Vault) scrubAnyMode(val any, sourceMode bool, extra ...string) any {
	if val == nil {
		return nil
	}
	rv := reflect.ValueOf(val)
	info := getTypeScrubInfo(rv.Type())
	if !info.needsScrub {
		return val
	}
	snap := v.loadScrubSnapshot()
	out, changed := v.scrubAnyReflect(rv, info, sourceMode, snap, extra)
	if !changed {
		return val
	}
	return out.Interface()
}

type redactOutcome uint8

const (
	redactUnhandled redactOutcome = iota
	redactUnchanged
	redactReplaced
)

func redactSensitiveValue(rv reflect.Value) (reflect.Value, redactOutcome) {
	if !rv.IsValid() {
		return rv, redactUnhandled
	}
	switch rv.Kind() {
	case reflect.String:
		if rv.Type() == jsonNumberType {
			return rv, redactUnchanged
		}
		if shouldRedactFieldString(rv.String()) {
			rep := reflect.New(rv.Type()).Elem()
			rep.SetString(RedactedPlaceholder)
			return rep, redactReplaced
		}
		return rv, redactUnchanged
	case reflect.Pointer:
		if rv.IsNil() || rv.Type().Elem().Kind() != reflect.String {
			return rv, redactUnhandled
		}
		elem, outcome := redactSensitiveValue(rv.Elem())
		if outcome != redactReplaced {
			return rv, outcome
		}
		ptr := reflect.New(rv.Type().Elem())
		ptr.Elem().Set(elem)
		return ptr, redactReplaced
	case reflect.Interface:
		if rv.IsNil() {
			return rv, redactUnhandled
		}
		elem, outcome := redactSensitiveValue(rv.Elem())
		if outcome != redactReplaced {
			return rv, outcome
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(elem)
		return out, redactReplaced
	case reflect.Slice:
		if rv.Type().Elem().Kind() != reflect.Uint8 || rv.Len() == 0 {
			return rv, redactUnhandled
		}
		raw := rv.Bytes()
		if rv.Type() == jsonRawMessageType {
			var str string
			if json.Unmarshal(raw, &str) == nil {
				if shouldRedactFieldString(str) {
					enc, _ := json.Marshal(RedactedPlaceholder)
					out := reflect.MakeSlice(rv.Type(), len(enc), len(enc))
					reflect.Copy(out, reflect.ValueOf(enc))
					return out, redactReplaced
				}
				return rv, redactUnchanged
			}
			return rv, redactUnhandled
		}
		if shouldRedactFieldString(string(raw)) {
			repBytes := []byte(RedactedPlaceholder)
			out := reflect.MakeSlice(rv.Type(), len(repBytes), len(repBytes))
			reflect.Copy(out, reflect.ValueOf(repBytes))
			return out, redactReplaced
		}
		return rv, redactUnchanged
	default:
		return rv, redactUnhandled
	}
}

func (v *Vault) scrubSensitiveCollection(rv reflect.Value, info *typeScrubInfo, sourceMode bool, snap *scrubSnapshot, extra []string) (reflect.Value, bool) {
	if !rv.IsValid() {
		return rv, false
	}
	if rv.Kind() == reflect.Interface && !rv.IsNil() {
		elem := rv.Elem()
		elemChanged := false
		var scElem reflect.Value
		scElem, elemChanged = v.scrubSensitiveCollection(elem, getTypeScrubInfo(elem.Type()), sourceMode, snap, extra)
		if !elemChanged {
			return rv, false
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(scElem)
		return out, true
	}
	if rv.Kind() == reflect.Slice && !rv.IsNil() && !info.isRawBytes {
		var out reflect.Value
		ensureCopy := func(upto int) {
			if !out.IsValid() {
				out = reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
				for j := 0; j < upto; j++ {
					out.Index(j).Set(rv.Index(j))
				}
			}
		}
		elemInfo := info.elem
		changed := false
		for i := 0; i < rv.Len(); i++ {
			item := rv.Index(i)
			if redItem, outcome := redactSensitiveValue(item); outcome != redactUnhandled {
				if outcome == redactReplaced {
					ensureCopy(i)
					out.Index(i).Set(redItem)
					changed = true
				} else if changed {
					out.Index(i).Set(item)
				}
				continue
			}
			scItem, itemChanged := v.scrubAnyReflect(item, elemInfo, sourceMode, snap, extra)
			if itemChanged {
				ensureCopy(i)
				out.Index(i).Set(scItem)
				changed = true
			} else if changed {
				out.Index(i).Set(item)
			}
		}
		if !changed {
			return rv, false
		}
		return out, true
	}
	return v.scrubAnyReflect(rv, info, sourceMode, snap, extra)
}

func shouldRedactFieldString(s string) bool {
	return s != "" && !IsAnyVaultRef(s) && !strings.HasPrefix(s, "[REDACTED") && !isSafeTemplatePlaceholder(s) && !isAlreadyMaskedBullet(s)
}

func mapStringField(rv reflect.Value, key string) string {
	kv := reflect.ValueOf(key)
	if rv.Type().Key() != kv.Type() {
		kv = kv.Convert(rv.Type().Key())
	}
	v := rv.MapIndex(kv)
	if !v.IsValid() {
		return ""
	}
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return ""
		}
		v = v.Elem()
	}
	if v.Kind() == reflect.String && v.Type() != jsonNumberType {
		return v.String()
	}
	return ""
}

func (v *Vault) scrubAnyReflect(rv reflect.Value, info *typeScrubInfo, sourceMode bool, snap *scrubSnapshot, extra []string) (reflect.Value, bool) {
	if !rv.IsValid() || !info.needsScrub {
		return rv, false
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return rv, false
		}
		elem := rv.Elem()
		elemInfo := getTypeScrubInfo(elem.Type())
		if !elemInfo.needsScrub {
			return rv, false
		}
		scrubbed, changed := v.scrubAnyReflect(elem, elemInfo, sourceMode, snap, extra)
		if !changed {
			return rv, false
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(scrubbed)
		return out, true
	case reflect.Pointer:
		if rv.IsNil() {
			return rv, false
		}
		elem, changed := v.scrubAnyReflect(rv.Elem(), info.elem, sourceMode, snap, extra)
		if !changed {
			return rv, false
		}
		ptr := reflect.New(rv.Type().Elem())
		ptr.Elem().Set(elem)
		return ptr, true
	case reflect.String:
		if info.isJSONNum {
			return rv, false
		}
		orig := rv.String()
		sc := v.scrubStringFast(orig, !sourceMode, snap, extra)
		if sc == orig {
			return rv, false
		}
		out := reflect.New(rv.Type()).Elem()
		out.SetString(sc)
		return out, true
	case reflect.Slice:
		if rv.IsNil() || rv.Len() == 0 {
			return rv, false
		}
		if info.isRawBytes {
			raw := rv.Bytes()
			if info.isJSONRaw && utf8.Valid(raw) {
				orig := string(raw)
				sc := v.scrubJSONWithSnap(orig, snap, extra)
				if sc == orig {
					return rv, false
				}
				scBytes := []byte(sc)
				out := reflect.MakeSlice(rv.Type(), len(scBytes), len(scBytes))
				reflect.Copy(out, reflect.ValueOf(scBytes))
				return out, true
			}
			if utf8.Valid(raw) {
				orig := string(raw)
				sc := v.scrubStringFast(orig, !sourceMode, snap, extra)
				if sc == orig {
					return rv, false
				}
				scBytes := []byte(sc)
				out := reflect.MakeSlice(rv.Type(), len(scBytes), len(scBytes))
				reflect.Copy(out, reflect.ValueOf(scBytes))
				return out, true
			}
			scBytes, changed := v.ScrubBytesInPlace(raw, extra...)
			if !changed {
				return rv, false
			}
			out := reflect.MakeSlice(rv.Type(), len(scBytes), len(scBytes))
			reflect.Copy(out, reflect.ValueOf(scBytes))
			return out, true
		}
		elemInfo := info.elem
		n := rv.Len()
		if info.elemKind == reflect.String && !elemInfo.isJSONNum {
			if len(extra) == 0 {
				return v.scrubDirectStringSlice(rv, info.elemSize, !sourceMode, snap)
			}
			var out reflect.Value
			changed := false
			base := rv.UnsafePointer()
			elemSize := info.elemSize
			for i := 0; i < n; i++ {
				orig := *(*string)(unsafe.Add(base, uintptr(i)*elemSize))
				sc := v.scrubTextWithExtra(orig, !sourceMode, extra)
				if sc != orig {
					if !changed {
						out = reflect.MakeSlice(rv.Type(), n, n)
						reflect.Copy(out, rv)
						changed = true
					}
					out.Index(i).SetString(sc)
				}
			}
			if !changed {
				return rv, false
			}
			return out, true
		}
		if info.elemKind == reflect.Struct && elemInfo.allDirectStrings {
			if len(elemInfo.fields) == 1 && len(extra) == 0 {
				f := elemInfo.fields[0]
				return v.scrubSingleStringStructSlice(rv, f.index, f.offset, info.elemSize, !sourceMode, snap)
			}
			var out reflect.Value
			changed := false
			base := rv.UnsafePointer()
			elemSize := info.elemSize
			elemOff := uintptr(0)
			includeKV := !sourceMode
			for i := 0; i < n; i++ {
				for _, f := range elemInfo.fields {
					orig := *(*string)(unsafe.Add(base, elemOff+f.offset))
					sc := v.scrubStringFast(orig, includeKV, snap, extra)
					if sc != orig {
						if !changed {
							out = reflect.MakeSlice(rv.Type(), n, n)
							reflect.Copy(out, rv)
							changed = true
						}
						out.Index(i).Field(f.index).SetString(sc)
					}
				}
				elemOff += elemSize
			}
			if !changed {
				return rv, false
			}
			return out, true
		}
		if info.elemKind == reflect.Struct {
			var out reflect.Value
			changed := false
			for i := 0; i < n; i++ {
				elem := rv.Index(i)
				scElem, elemChanged := v.scrubStructReflect(elem, elemInfo, sourceMode, snap, extra)
				if elemChanged {
					if !changed {
						out = reflect.MakeSlice(rv.Type(), n, n)
						for j := 0; j < i; j++ {
							out.Index(j).Set(rv.Index(j))
						}
						changed = true
					}
					out.Index(i).Set(scElem)
				} else if changed {
					out.Index(i).Set(elem)
				}
			}
			if !changed {
				return rv, false
			}
			return out, true
		}
		var out reflect.Value
		changed := false
		for i := 0; i < n; i++ {
			elem := rv.Index(i)
			scElem, elemChanged := v.scrubAnyReflect(elem, elemInfo, sourceMode, snap, extra)
			if elemChanged {
				if !changed {
					out = reflect.MakeSlice(rv.Type(), n, n)
					for j := 0; j < i; j++ {
						out.Index(j).Set(rv.Index(j))
					}
					changed = true
				}
				out.Index(i).Set(scElem)
			} else if changed {
				out.Index(i).Set(elem)
			}
		}
		if !changed {
			return rv, false
		}
		return out, true
	case reflect.Array:
		var out reflect.Value
		changed := false
		elemInfo := info.elem
		for i := 0; i < rv.Len(); i++ {
			elem := rv.Index(i)
			scElem, elemChanged := v.scrubAnyReflect(elem, elemInfo, sourceMode, snap, extra)
			if elemChanged {
				if !changed {
					out = reflect.New(rv.Type()).Elem()
					out.Set(rv)
					changed = true
				}
				out.Index(i).Set(scElem)
			}
		}
		if !changed {
			return rv, false
		}
		return out, true
	case reflect.Map:
		if rv.IsNil() || rv.Len() == 0 {
			return rv, false
		}
		var out reflect.Value
		ensureCopy := func() {
			if !out.IsValid() {
				out = reflect.MakeMapWithSize(rv.Type(), rv.Len())
				cpIter := rv.MapRange()
				for cpIter.Next() {
					out.SetMapIndex(cpIter.Key(), cpIter.Value())
				}
			}
		}
		changed := false
		mapSourceMode := sourceMode
		if !mapSourceMode && rv.Type().Key().Kind() == reflect.String {
			if tn := mapStringField(rv, "toolName"); tn == "flow_inspect" || tn == "flow_upsert" {
				mapSourceMode = true
			} else if ak := mapStringField(rv, "approvalKind"); ak == "flow_run" {
				mapSourceMode = true
			}
		}
		valInfo := info.elem
		iter := rv.MapRange()
		for iter.Next() {
			mk := iter.Key()
			mv := iter.Value()
			keyStr := ""
			if mk.Kind() == reflect.String {
				keyStr = mk.String()
			}
			isFilePathKey := mapSourceMode && (strings.Contains(keyStr, "/") || strings.Contains(keyStr, "\\"))
			if keyStr != "" && !isFilePathKey && isSensitiveFieldName(keyStr) {
				if redVal, outcome := redactSensitiveValue(mv); outcome != redactUnhandled {
					if outcome == redactReplaced {
						ensureCopy()
						out.SetMapIndex(mk, redVal)
						changed = true
					}
					continue
				}
				scVal, valChanged := v.scrubSensitiveCollection(mv, valInfo, mapSourceMode, snap, extra)
				if valChanged {
					ensureCopy()
					out.SetMapIndex(mk, scVal)
					changed = true
				}
				continue
			}
			childSourceMode := mapSourceMode || keyStr == "fileContents" || keyStr == "rawYaml" || keyStr == "flowYaml"
			scVal, valChanged := v.scrubAnyReflect(mv, valInfo, childSourceMode, snap, extra)
			if valChanged {
				ensureCopy()
				out.SetMapIndex(mk, scVal)
				changed = true
			}
		}
		if !changed {
			return rv, false
		}
		return out, true
	case reflect.Struct:
		return v.scrubStructReflect(rv, info, sourceMode, snap, extra)
	default:
		return rv, false
	}
}

func (v *Vault) scrubDirectStringSlice(rv reflect.Value, elemSize uintptr, includeKV bool, snap *scrubSnapshot) (reflect.Value, bool) {
	n := rv.Len()
	base := rv.UnsafePointer()
	minLen := int(^uint(0) >> 1)
	if snap != nil {
		minLen = snap.minLen
	}
	var out reflect.Value
	changed := false
	off := uintptr(0)
	for i := 0; i < n; i++ {
		orig := *(*string)(unsafe.Add(base, off))
		off += elemSize
		if orig == "" {
			continue
		}
		mask := scanScrubMask(orig)
		if mask&cmAnyPossibleTrigger == 0 && len(orig) < minLen {
			continue
		}
		sc, scChanged := v.scrubTextNoExtraFromMask(orig, mask, includeKV, snap)
		if scChanged {
			if !changed {
				out = reflect.MakeSlice(rv.Type(), n, n)
				reflect.Copy(out, rv)
				changed = true
			}
			out.Index(i).SetString(sc)
		}
	}
	if !changed {
		return rv, false
	}
	return out, true
}

func (v *Vault) scrubSingleStringStructSlice(rv reflect.Value, fieldIdx int, fieldOffset, elemSize uintptr, includeKV bool, snap *scrubSnapshot) (reflect.Value, bool) {
	n := rv.Len()
	base := rv.UnsafePointer()
	minLen := int(^uint(0) >> 1)
	if snap != nil {
		minLen = snap.minLen
	}
	var out reflect.Value
	changed := false
	off := fieldOffset
	for i := 0; i < n; i++ {
		orig := *(*string)(unsafe.Add(base, off))
		off += elemSize
		if orig == "" {
			continue
		}
		mask := scanScrubMask(orig)
		if mask&cmAnyPossibleTrigger == 0 && len(orig) < minLen {
			continue
		}
		sc, scChanged := v.scrubTextNoExtraFromMask(orig, mask, includeKV, snap)
		if scChanged {
			if !changed {
				out = reflect.MakeSlice(rv.Type(), n, n)
				reflect.Copy(out, rv)
				changed = true
			}
			out.Index(i).Field(fieldIdx).SetString(sc)
		}
	}
	if !changed {
		return rv, false
	}
	return out, true
}

func (v *Vault) scrubStructReflect(rv reflect.Value, info *typeScrubInfo, sourceMode bool, snap *scrubSnapshot, extra []string) (reflect.Value, bool) {
	var out reflect.Value
	changed := false
	ensureCopy := func() {
		if !changed {
			out = reflect.New(rv.Type()).Elem()
			out.Set(rv)
			changed = true
		}
	}
	for _, f := range info.fields {
		fv := rv.Field(f.index)
		if !f.sensitive && f.kind == reflect.String && !f.isJSONNumber {
			orig := fv.String()
			sc := v.scrubStringFast(orig, !sourceMode, snap, extra)
			if sc != orig {
				ensureCopy()
				out.Field(f.index).SetString(sc)
			}
			continue
		}
		if f.sensitive {
			if redVal, outcome := redactSensitiveValue(fv); outcome != redactUnhandled {
				if outcome == redactReplaced {
					ensureCopy()
					out.Field(f.index).Set(redVal)
				}
				continue
			}
			if f.kind == reflect.Slice {
				scVal, fChanged := v.scrubSensitiveCollection(fv, f.info, sourceMode, snap, extra)
				if fChanged {
					ensureCopy()
					out.Field(f.index).Set(scVal)
				}
				continue
			}
		}
		scVal, fChanged := v.scrubAnyReflect(fv, f.info, sourceMode, snap, extra)
		if fChanged {
			ensureCopy()
			out.Field(f.index).Set(scVal)
		}
	}
	if !changed {
		return rv, false
	}
	return out, true
}

// IsSensitiveFieldName reports whether a JSON/header/struct field name holds secret material.
func IsSensitiveFieldName(key string) bool {
	return isSensitiveFieldName(key)
}

func hasBytesSuffixString(b []byte, suffix string) bool {
	return len(b) >= len(suffix) && string(b[len(b)-len(suffix):]) == suffix
}

func isSensitiveFieldName(key string) bool {
	start, end := 0, len(key)
	for start < end && isASCIIWhitespace(key[start]) {
		start++
	}
	for end > start && isASCIIWhitespace(key[end-1]) {
		end--
	}
	if start == end {
		return false
	}
	raw := key[start:end]
	if len(raw) > 128 {
		return isSensitiveFieldNameSlow(key)
	}

	var lowerBuf [128]byte
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c >= utf8.RuneSelf {
			return isSensitiveFieldNameSlow(key)
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		lowerBuf[i] = c
	}
	switch string(lowerBuf[:len(raw)]) {
	case "patchtoken", "patch_token", "patch-token",
		"approvaltoken", "approval_token", "approval-token",
		"hitltoken", "hitl_token", "hitl-token",
		"tokenusage", "token_usage", "tokenusagejson", "token_usage_json",
		"zerotokens", "zero_tokens",
		"maxtokens", "max_tokens", "prompttokens", "prompt_tokens",
		"completiontokens", "completion_tokens", "totaltokens", "total_tokens":
		return false
	}

	var joinedBuf [128]byte
	joinedLen := 0
	curStart := 0
	lastStart, lastEnd := 0, 0
	prevStart, prevEnd := 0, 0
	numTokens := 0

	flush := func() {
		if joinedLen > curStart {
			prevStart, prevEnd = lastStart, lastEnd
			lastStart, lastEnd = curStart, joinedLen
			curStart = joinedLen
			numTokens++
		}
	}

	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '_' || c == '-' || c == '.' || c == ' ' || c == '/' {
			flush()
			continue
		}
		if c >= 'A' && c <= 'Z' && joinedLen > curStart {
			prev := raw[i-1]
			nextLower := i+1 < len(raw) && raw[i+1] >= 'a' && raw[i+1] <= 'z'
			if (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') || (prev >= 'A' && prev <= 'Z' && nextLower) {
				flush()
			}
		}
		joinedBuf[joinedLen] = lowerBuf[i]
		joinedLen++
	}
	flush()

	if numTokens == 0 {
		return false
	}
	last := joinedBuf[lastStart:lastEnd]
	switch string(last) {
	case "ref", "refs", "path", "paths", "mode", "kind", "type", "status",
		"count", "counts", "len", "length", "usage", "usagejson",
		"description", "desc", "label", "hint", "prompt", "prompts",
		"enabled", "required", "id", "ids", "name", "field", "prefix",
		"source", "policy", "version", "at", "time", "ms", "fp":
		return false
	case "secret", "secrets", "password", "passwords", "passwd", "pwd", "pass", "passphrase",
		"authorization", "token", "tokens", "cookie", "cookies", "credential", "credentials":
		return true
	case "key", "keys":
		if numTokens >= 2 {
			switch string(joinedBuf[prevStart:prevEnd]) {
			case "api", "access", "secret", "private", "auth", "signing", "master",
				"client", "encryption", "ssh", "session", "bearer", "webhook", "r2":
				return true
			}
		}
	}

	joined := joinedBuf[:joinedLen]
	switch joined[joinedLen-1] {
	case 'd':
		return hasBytesSuffixString(joined, "password") || hasBytesSuffixString(joined, "passwd")
	case 's':
		return hasBytesSuffixString(joined, "passwords")
	case 'e':
		return hasBytesSuffixString(joined, "passphrase") || hasBytesSuffixString(joined, "setcookie")
	case 'y':
		return hasBytesSuffixString(joined, "apikey") ||
			hasBytesSuffixString(joined, "accesskey") ||
			hasBytesSuffixString(joined, "secretkey") ||
			hasBytesSuffixString(joined, "privatekey")
	case 't':
		return hasBytesSuffixString(joined, "clientsecret")
	case 'n':
		return hasBytesSuffixString(joined, "accesstoken") ||
			hasBytesSuffixString(joined, "refreshtoken") ||
			hasBytesSuffixString(joined, "authtoken") ||
			hasBytesSuffixString(joined, "apitoken") ||
			hasBytesSuffixString(joined, "bearertoken") ||
			hasBytesSuffixString(joined, "sessiontoken") ||
			hasBytesSuffixString(joined, "idtoken") ||
			hasBytesSuffixString(joined, "oauthtoken") ||
			hasBytesSuffixString(joined, "authorization")
	}
	return false
}

func isSensitiveFieldNameSlow(key string) bool {
	raw := strings.TrimSpace(key)
	if raw == "" {
		return false
	}
	lower := strings.ToLower(raw)
	switch lower {
	case "patchtoken", "patch_token", "patch-token",
		"approvaltoken", "approval_token", "approval-token",
		"hitltoken", "hitl_token", "hitl-token",
		"tokenusage", "token_usage", "tokenusagejson", "token_usage_json",
		"zerotokens", "zero_tokens",
		"maxtokens", "max_tokens", "prompttokens", "prompt_tokens",
		"completiontokens", "completion_tokens", "totaltokens", "total_tokens":
		return false
	}

	tokens := splitKeyTokens(raw)
	if len(tokens) == 0 {
		return false
	}
	last := tokens[len(tokens)-1]
	switch last {
	case "ref", "refs", "path", "paths", "mode", "kind", "type", "status",
		"count", "counts", "len", "length", "usage", "usagejson",
		"description", "desc", "label", "hint", "prompt", "prompts",
		"enabled", "required", "id", "ids", "name", "field", "prefix",
		"source", "policy", "version", "at", "time", "ms", "fp":
		return false
	}

	switch last {
	case "secret", "secrets", "password", "passwords", "passwd", "pwd", "pass", "passphrase",
		"authorization", "token", "tokens", "cookie", "cookies", "credential", "credentials":
		return true
	case "key", "keys":
		if len(tokens) >= 2 {
			prev := tokens[len(tokens)-2]
			switch prev {
			case "api", "access", "secret", "private", "auth", "signing", "master",
				"client", "encryption", "ssh", "session", "bearer", "webhook", "r2":
				return true
			}
		}
	}

	joined := strings.Join(tokens, "")
	for _, suf := range []string{
		"password", "passwords", "passwd", "passphrase", "apikey", "accesskey",
		"secretkey", "privatekey", "clientsecret", "accesstoken", "refreshtoken",
		"authtoken", "apitoken", "bearertoken", "sessiontoken", "idtoken",
		"oauthtoken", "setcookie", "authorization",
	} {
		if strings.HasSuffix(joined, suf) {
			return true
		}
	}
	return false
}

func splitKeyTokens(s string) []string {
	var tokens []string
	var cur []rune
	runes := []rune(s)
	flush := func() {
		if len(cur) > 0 {
			tokens = append(tokens, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	for i, r := range runes {
		if r == '_' || r == '-' || r == '.' || r == ' ' || r == '/' {
			flush()
			continue
		}
		if unicode.IsUpper(r) && len(cur) > 0 {
			prev := runes[i-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		cur = append(cur, unicode.ToLower(r))
	}
	flush()
	return tokens
}
