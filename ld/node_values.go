package ld

import (
	"encoding/json"
	"reflect"
)

// minIndexedValues is the number of values of a property from which an index is used to find duplicates.
// For fewer values it is faster to compare them.
const minIndexedValues = 8

// nodeValues adds values to the nodes in a node map without duplicates, like AddValue.
// nodeValues has an index for properties with many values.
type nodeValues struct {
	indexes map[nodeProperty]*valueIndex
	work    *workCounter
}

// nodeProperty identifies a property of a node.
type nodeProperty struct {
	node     uintptr
	property string
}

type valueIndex struct {
	// node keeps the node in memory, so no other node can get the same address
	node map[string]interface{}
	keys map[valueKey]struct{}
}

// valueKey has the parts of a value that CompareValues uses, so two values are equal if their keys are. It has the text
// of a JSON literal that is an object or an array. That is the same comparison, as long as a document has one Go type for
// numbers, like the result of the JSON decoder.
type valueKey struct {
	kind                        valueKind
	value, typ, language, index interface{}
}

type valueKind int

const (
	scalarKind valueKind = iota
	referenceKind
	valueObjectKind
	jsonLiteralKind
)

func newNodeValues(work *workCounter) *nodeValues {
	return &nodeValues{indexes: make(map[nodeProperty]*valueIndex), work: work}
}

// add has the same result as AddValue(node, property, value, true, false, false, false).
func (nv *nodeValues) add(node map[string]interface{}, property string, value interface{}) {
	if values, isArray := value.([]interface{}); isArray && len(values) > 0 {
		for _, v := range values {
			nv.add(node, property, v)
		}
		return
	}
	_ = nv.work.spend(valueWork(value)) // the caller checks the limit for the next element
	existing, _ := node[property].([]interface{})
	if len(existing) < minIndexedValues {
		AddValue(node, property, value, true, false, false, false)
		return
	}
	if IsList(value) {
		// a list never equals another value
		node[property] = append(existing, value)
		return
	}
	key, hasKey := newValueKey(value)
	if !hasKey {
		AddValue(node, property, value, true, false, false, false)
		return
	}

	id := nodeProperty{node: reflect.ValueOf(node).Pointer(), property: property}
	index, found := nv.indexes[id]
	if !found {
		index = &valueIndex{node: node, keys: make(map[valueKey]struct{}, 2*len(existing))}
		for _, v := range existing {
			if k, ok := newValueKey(v); ok {
				index.keys[k] = struct{}{}
			}
		}
		nv.indexes[id] = index
	}
	if _, duplicate := index.keys[key]; !duplicate {
		index.keys[key] = struct{}{}
		node[property] = append(existing, value)
	}
}

// newValueKey returns the key of a value. It returns false if the value has none, and must be compared with CompareValues.
func newValueKey(value interface{}) (valueKey, bool) {
	key := valueKey{kind: scalarKind, value: value}
	if object, isObject := value.(map[string]interface{}); isObject {
		if literal, isValue := object["@value"]; isValue {
			key = valueKey{
				kind: valueObjectKind, value: literal,
				typ: object["@type"], language: object["@language"], index: object["@index"],
			}
			switch literal.(type) {
			case map[string]interface{}, []interface{}:
				text, err := json.Marshal(literal)
				if err != nil {
					return valueKey{}, false
				}
				key.kind, key.value = jsonLiteralKind, string(text)
			}
		} else if id, isReference := object["@id"]; isReference {
			key = valueKey{kind: referenceKind, value: id}
		} else {
			return valueKey{}, false
		}
	}
	for _, part := range [...]interface{}{key.value, key.typ, key.language, key.index} {
		switch part.(type) {
		case nil, string, bool, float64, json.Number:
		default:
			// other types may not be comparable
			return valueKey{}, false
		}
	}
	return key, true
}
