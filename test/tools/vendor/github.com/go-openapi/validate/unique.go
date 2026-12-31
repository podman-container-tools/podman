// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package validate

import (
	"hash/maphash"
	"math"
	"reflect"
	"slices"
)

// smallUniqueSet is the number of items up to which comparing every pair of items costs less than a map or a hash.
//
// Measured on strings and small objects: pairwise wins at 5 items, loses at 6.
const smallUniqueSet = 5

// smallScalarSet is the number of scalars up to which comparing every pair with == costs less than a map.
//
// Measured: pairwise wins up to about 24 UUIDs, 32 short strings, 44 pointers to strings and over 64 integers.
const smallScalarSet = 16

// hasDuplicateItems returns true if two items of a slice are deeply equal, as [reflect.DeepEqual] defines it.
//
// The check takes a time proportional to the size of the data: items of a basic kind go into a map,
// other items are grouped by a hash of their content and compared within their group only.
func hasDuplicateItems(slice reflect.Value) bool {
	size := slice.Len()

	switch slice.Type().Elem().Kind() {
	case reflect.String:
		return hasDuplicateKey(size, func(i int) string { return slice.Index(i).String() })
	case reflect.Bool:
		return hasDuplicateKey(size, func(i int) bool { return slice.Index(i).Bool() })
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return hasDuplicateKey(size, func(i int) int64 { return slice.Index(i).Int() })
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return hasDuplicateKey(size, func(i int) uint64 { return slice.Index(i).Uint() })
	case reflect.Float32, reflect.Float64:
		return hasDuplicateKey(size, func(i int) float64 { return slice.Index(i).Float() })
	case reflect.Complex64, reflect.Complex128:
		return hasDuplicateKey(size, func(i int) complex128 { return slice.Index(i).Complex() })
	case reflect.Interface:
		return hasDuplicateDynamic(slice)
	case reflect.Pointer:
		return hasDuplicatePointer(slice)
	default:
		return hasDuplicateValue(itemSet{slice: slice})
	}
}

// hasDuplicateKey checks items of a basic kind, read as keys of type K.
//
// Go compares these keys with ==, which gives the same result as [reflect.DeepEqual] for basic kinds:
// a NaN differs from every number, both zeros are equal.
func hasDuplicateKey[K comparable](size int, key func(int) K) bool {
	if size <= smallUniqueSet {
		for i := range size {
			item := key(i)
			for j := range i {
				if item == key(j) {
					return true
				}
			}
		}

		return false
	}

	seen := make(map[K]struct{}, size)
	for i := range size {
		item := key(i)
		if _, found := seen[item]; found {
			return true
		}
		seen[item] = struct{}{}
	}

	return false
}

// hasDuplicateDynamic checks a slice of interfaces.
//
// Items that hold nil or a value of a basic kind go into a map: Go compares interface keys by dynamic type and ==,
// which gives the same result as [reflect.DeepEqual] for these values. A basic value never equals a composite one,
// so the other items are checked apart.
//
// The map beats comparing every pair at any size: it allocates nothing up to 8 entries.
func hasDuplicateDynamic(slice reflect.Value) bool {
	size := slice.Len()
	seen := make(map[any]struct{}, size)
	var composite []int
	for i := range size {
		item := slice.Index(i).Interface()
		if !isBasic(item) {
			if composite == nil {
				composite = make([]int, 0, size-i)
			}
			composite = append(composite, i)

			continue
		}

		if _, found := seen[item]; found {
			return true
		}
		seen[item] = struct{}{}
	}

	if len(composite) == 0 {
		return false
	}

	return hasDuplicateValue(itemSet{slice: slice, indices: composite})
}

// pointerKey identifies the value behind a pointer to a basic kind.
//
// [reflect.DeepEqual] finds two pointers equal when they are the same pointer, or when the values they point to are equal.
// Only a NaN tells these apart: nan holds the address of a pointer to a NaN, so that it equals itself and nothing else.
type pointerKey[V comparable] struct {
	value V
	nan   uintptr
	null  bool
}

// hasDuplicatePointer checks a slice of pointers. Pointers to a basic kind are read as keys, other pointers go to the hasher.
func hasDuplicatePointer(slice reflect.Value) bool {
	size := slice.Len()

	switch slice.Type().Elem().Elem().Kind() {
	case reflect.String:
		return hasDuplicateKey(size, pointerKeyOf(slice, reflect.Value.String))
	case reflect.Bool:
		return hasDuplicateKey(size, pointerKeyOf(slice, reflect.Value.Bool))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return hasDuplicateKey(size, pointerKeyOf(slice, reflect.Value.Int))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return hasDuplicateKey(size, pointerKeyOf(slice, reflect.Value.Uint))
	case reflect.Float32, reflect.Float64:
		return hasDuplicateKey(size, func(i int) pointerKey[float64] {
			pointer := slice.Index(i)
			if pointer.IsNil() {
				return pointerKey[float64]{null: true}
			}
			f := pointer.Elem().Float()
			if math.IsNaN(f) {
				return pointerKey[float64]{nan: pointer.Pointer()}
			}

			return pointerKey[float64]{value: f}
		})
	case reflect.Complex64, reflect.Complex128:
		return hasDuplicateKey(size, func(i int) pointerKey[complex128] {
			pointer := slice.Index(i)
			if pointer.IsNil() {
				return pointerKey[complex128]{null: true}
			}
			c := pointer.Elem().Complex()
			if math.IsNaN(real(c)) || math.IsNaN(imag(c)) {
				return pointerKey[complex128]{nan: pointer.Pointer()}
			}

			return pointerKey[complex128]{value: c}
		})
	default:
		return hasDuplicateValue(itemSet{slice: slice})
	}
}

// pointerKeyOf reads the pointers of a slice as keys. read gets the value behind a pointer.
func pointerKeyOf[V comparable](slice reflect.Value, read func(reflect.Value) V) func(int) pointerKey[V] {
	return func(i int) pointerKey[V] {
		pointer := slice.Index(i)
		if pointer.IsNil() {
			return pointerKey[V]{null: true}
		}

		return pointerKey[V]{value: read(pointer.Elem())}
	}
}

// hasDuplicateScalar checks a slice of scalars with ==.
func hasDuplicateScalar[T comparable](items []T) bool {
	if len(items) <= smallScalarSet {
		for i, item := range items {
			if slices.Contains(items[:i], item) {
				return true
			}
		}

		return false
	}

	seen := make(map[T]struct{}, len(items))
	for _, item := range items {
		if _, found := seen[item]; found {
			return true
		}
		seen[item] = struct{}{}
	}

	return false
}

// scalarPointerKey identifies the value behind a pointer to a scalar.
//
// It follows the same rules as [pointerKey]: nan holds a pointer to a NaN, so that it equals itself and nothing else.
type scalarPointerKey[T comparable] struct {
	value T
	nan   *T
	null  bool
}

func keyOfScalarPointer[T comparable](pointer *T) scalarPointerKey[T] {
	if pointer == nil {
		return scalarPointerKey[T]{null: true}
	}

	value := *pointer
	if isNaN(value) {
		return scalarPointerKey[T]{nan: pointer}
	}

	return scalarPointerKey[T]{value: value}
}

// isNaN returns true for a NaN, the only scalar that differs from itself.
func isNaN[T comparable](value T) bool {
	return value != value //nolint:gocritic // only a NaN differs from itself
}

// hasDuplicateScalarPointer checks a slice of pointers to scalars.
func hasDuplicateScalarPointer[T comparable](items []*T) bool {
	if len(items) <= smallScalarSet {
		for i, item := range items {
			key := keyOfScalarPointer(item)
			for _, previous := range items[:i] {
				if key == keyOfScalarPointer(previous) {
					return true
				}
			}
		}

		return false
	}

	seen := make(map[scalarPointerKey[T]]struct{}, len(items))
	for _, item := range items {
		key := keyOfScalarPointer(item)
		if _, found := seen[key]; found {
			return true
		}
		seen[key] = struct{}{}
	}

	return false
}

// isBasic returns true for nil and for values of a basic kind: booleans, numbers and strings.
func isBasic(item any) bool {
	if item == nil {
		return true
	}

	switch reflect.TypeOf(item).Kind() {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		return true
	default:
		return false
	}
}

// itemSet selects items of a slice: the items at indices, or all items when indices is nil.
type itemSet struct {
	slice   reflect.Value
	indices []int
}

func (s itemSet) len() int {
	if s.indices == nil {
		return s.slice.Len()
	}

	return len(s.indices)
}

func (s itemSet) at(k int) reflect.Value {
	if s.indices == nil {
		return s.slice.Index(k)
	}

	return s.slice.Index(s.indices[k])
}

// hasDuplicateValue checks items of any kind.
func hasDuplicateValue(set itemSet) bool {
	if set.len() <= smallUniqueSet {
		return hasDuplicatePair(set)
	}

	return hasDuplicateHash(set)
}

// hasDuplicatePair compares every item with all the items before it.
func hasDuplicatePair(set itemSet) bool {
	size := set.len()
	unique := make([]any, 0, size)
	for k := range size {
		item := set.at(k).Interface()
		for _, previous := range unique {
			if reflect.DeepEqual(item, previous) {
				return true
			}
		}
		unique = append(unique, item)
	}

	return false
}

// hasDuplicateHash groups items by a hash of their content and compares them within their group only.
//
// Items that contain a cycle have no hash: they are compared pairwise, among themselves only.
// A value that contains a cycle never equals a value that does not.
func hasDuplicateHash(set itemSet) bool {
	size := set.len()
	hasher := itemHasher{seed: maphash.MakeSeed()}

	// latest maps a hash to the position (counted from 1) of the latest item with that hash.
	// previous chains every item to the item before it with the same hash.
	latest := make(map[uint64]int, size)
	previous := make([]int, size)
	var cyclic []int

	for k := range size {
		item := set.at(k)
		hash, ok := hasher.sum(item, k)
		if !ok {
			cyclic = append(cyclic, set.index(k))

			continue
		}

		for j := latest[hash]; j > 0; j = previous[j-1] {
			if reflect.DeepEqual(item.Interface(), set.at(j-1).Interface()) {
				return true
			}
		}

		previous[k] = latest[hash]
		latest[hash] = k + 1
	}

	if len(cyclic) <= 1 {
		return false
	}

	return hasDuplicatePair(itemSet{slice: set.slice, indices: cyclic})
}

func (s itemSet) index(k int) int {
	if s.indices == nil {
		return k
	}

	return s.indices[k]
}

// refKey identifies the content behind a pointer, map or slice.
//
// A pointer to a struct and a pointer to its first field share an address, so do s[:2] and s[:3]:
// the type and the length tell them apart.
type refKey struct {
	addr uintptr
	typ  reflect.Type
	len  int
}

// itemHasher hashes values in such a way that deeply equal values get the same hash.
//
// The hash is seeded: a caller that supplies the values cannot pick them to share a hash.
type itemHasher struct {
	seed maphash.Seed

	// sums caches the hash of the content behind a reference: shared content is hashed once.
	sums map[refKey]uint64

	// visiting holds the references on the way from the hashed item to the current value.
	visiting map[refKey]struct{}

	// enclosing is the address of the closest reference that contains the current value, 0 outside any reference.
	enclosing uintptr

	// item is the position of the hashed item.
	item int
}

// sum hashes an item. It returns false for an item that contains a cycle: such an item has no hash.
func (h *itemHasher) sum(v reflect.Value, item int) (uint64, bool) {
	h.item = item
	h.enclosing = 0

	var digest maphash.Hash
	digest.SetSeed(h.seed)
	if !h.write(&digest, v) {
		return 0, false
	}

	return digest.Sum64(), true
}

// write adds a value to a digest. Whatever [reflect.DeepEqual] finds equal is written alike.
func (h *itemHasher) write(digest *maphash.Hash, v reflect.Value) bool {
	kind := v.Kind()
	maphash.WriteComparable(digest, kind)

	switch kind {
	case reflect.Bool:
		maphash.WriteComparable(digest, v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		maphash.WriteComparable(digest, v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		maphash.WriteComparable(digest, v.Uint())
	case reflect.Float32, reflect.Float64:
		h.writeFloat(digest, v.Float())
	case reflect.Complex64, reflect.Complex128:
		h.writeFloat(digest, real(v.Complex()))
		h.writeFloat(digest, imag(v.Complex()))
	case reflect.String:
		maphash.WriteComparable(digest, v.Len())
		_, _ = digest.WriteString(v.String())
	case reflect.Array:
		return h.writeItems(digest, v)
	case reflect.Struct:
		for i := range v.NumField() { //nolint:modernize // Value.Fields allocates a StructField for every field
			if !h.write(digest, v.Field(i)) {
				return false
			}
		}
	case reflect.Interface:
		maphash.WriteComparable(digest, v.IsNil())
		if v.IsNil() {
			return true
		}
		// values of distinct types are never equal: the type keeps them apart
		elem := v.Elem()
		maphash.WriteComparable(digest, elem.Type())

		return h.write(digest, elem)
	case reflect.Pointer, reflect.Map, reflect.Slice:
		maphash.WriteComparable(digest, v.IsNil())
		if v.IsNil() {
			return true
		}
		sum, ok := h.reference(v)
		if !ok {
			return false
		}
		maphash.WriteComparable(digest, sum)
	default:
		// Functions, channels and unsafe pointers are equal to themselves at most: their kind is enough.
	}

	return true
}

// reference hashes the content behind a non-nil pointer, map or slice.
//
// It returns false when this content is already being hashed, that is for a value that contains a cycle.
func (h *itemHasher) reference(v reflect.Value) (uint64, bool) {
	key := refKey{addr: v.Pointer(), typ: v.Type()}
	if v.Kind() == reflect.Slice {
		key.len = v.Len()
	}

	if sum, ok := h.sums[key]; ok {
		return sum, true
	}
	if _, cyclic := h.visiting[key]; cyclic {
		return 0, false
	}

	if h.sums == nil {
		h.sums = make(map[refKey]uint64)
		h.visiting = make(map[refKey]struct{})
	}
	h.visiting[key] = struct{}{}
	enclosing := h.enclosing
	h.enclosing = key.addr

	var digest maphash.Hash
	digest.SetSeed(h.seed)
	var ok bool
	switch v.Kind() {
	case reflect.Pointer:
		ok = h.write(&digest, v.Elem())
	case reflect.Map:
		ok = h.writeEntries(&digest, v)
	default:
		ok = h.writeItems(&digest, v)
	}

	h.enclosing = enclosing
	delete(h.visiting, key)
	if !ok {
		return 0, false
	}

	sum := digest.Sum64()
	h.sums[key] = sum

	return sum, true
}

// writeItems adds the items of an array or slice to a digest, in their order.
func (h *itemHasher) writeItems(digest *maphash.Hash, v reflect.Value) bool {
	size := v.Len()
	maphash.WriteComparable(digest, size)
	for i := range size {
		if !h.write(digest, v.Index(i)) {
			return false
		}
	}

	return true
}

// writeEntries adds the entries of a map to a digest.
//
// The order of a map is not defined: every entry is hashed apart and the hashes are added up.
func (h *itemHasher) writeEntries(digest *maphash.Hash, v reflect.Value) bool {
	var entries uint64
	for iter := v.MapRange(); iter.Next(); {
		var entry maphash.Hash
		entry.SetSeed(h.seed)
		if !h.write(&entry, iter.Key()) || !h.write(&entry, iter.Value()) {
			return false
		}
		entries += entry.Sum64()
	}

	maphash.WriteComparable(digest, v.Len())
	maphash.WriteComparable(digest, entries)

	return true
}

// writeFloat adds a floating point number to a digest.
//
// The two zeros are equal and are written alike.
//
// A NaN differs from every number, but [reflect.DeepEqual] finds two values equal without looking inside
// when they share a pointer, map or slice. writeFloat writes a NaN as the address of the closest such reference,
// or as the position of the item when there is none. Two items that share a NaN this way get the same hash,
// two NaN items never do.
func (h *itemHasher) writeFloat(digest *maphash.Hash, f float64) {
	if math.IsNaN(f) {
		maphash.WriteComparable(digest, true)
		if h.enclosing != 0 {
			maphash.WriteComparable(digest, h.enclosing)
		} else {
			maphash.WriteComparable(digest, h.item)
		}

		return
	}

	if f == 0 {
		f = 0 // -0 becomes +0
	}
	maphash.WriteComparable(digest, false)
	maphash.WriteComparable(digest, f)
}
