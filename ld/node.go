// Copyright 2015-2017 Piprate Limited
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// This file has been modified by the contributors of https://github.com/nuts-foundation/json-gold

package ld

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/piprate/json-gold/ld/internal/jsoncanonicalizer"
)

// Node is the value of a subject, predicate or object
// i.e. a IRI reference, blank node or literal.
type Node interface {
	// GetValue returns the node's value.
	GetValue() string

	// Equal returns true if this node is equal to the given node.
	Equal(n Node) bool
}

// Literal represents a literal value.
type Literal struct {
	Value    string
	Datatype string
	Language string
}

// NewLiteral creates a new instance of Literal.
func NewLiteral(value string, datatype string, language string) Literal {
	l := Literal{
		Value:    value,
		Language: language,
	}

	if datatype != "" {
		l.Datatype = datatype
	} else {
		l.Datatype = XSDString
	}

	return l
}

// GetValue returns the node's value.
func (l Literal) GetValue() string {
	return l.Value
}

// Equal returns true if this node is equal to the given node.
func (l Literal) Equal(n Node) bool {
	ol, ok := n.(*Literal)
	if !ok {
		return false
	}

	if l.Value != ol.Value {
		return false
	}

	if l.Language != ol.Language {
		return false
	}

	if l.Datatype != ol.Datatype {
		return false
	}

	return true
}

// IRI represents an IRI value.
type IRI struct {
	Value string
}

// NewIRI creates a new instance of IRI.
func NewIRI(iri string) IRI {
	i := IRI{
		Value: iri,
	}

	return i
}

// GetValue returns the node's value.
func (iri IRI) GetValue() string {
	return iri.Value
}

// Equal returns true if this node is equal to the given node.
func (iri IRI) Equal(n Node) bool {
	if oiri, ok := n.(*IRI); ok {
		return iri.Value == oiri.Value
	}

	return false
}

// BlankNode represents a blank node value.
type BlankNode struct {
	Attribute string
}

// NewBlankNode creates a new instance of BlankNode.
func NewBlankNode(attribute string) BlankNode {
	bn := BlankNode{
		Attribute: attribute,
	}

	return bn
}

// GetValue returns the node's value.
func (bn BlankNode) GetValue() string {
	return bn.Attribute
}

// Equal returns true if this node is equal to the given node.
func (bn BlankNode) Equal(n Node) bool {
	if obn, ok := n.(*BlankNode); ok {
		return bn.Attribute == obn.Attribute
	}

	return false
}

// IsBlankNode returns true if the given node is a blank node
func IsBlankNode(node Node) bool {
	_, isBlankNode := node.(BlankNode)
	return isBlankNode
}

// IsIRI returns true if the given node is an IRI node
func IsIRI(node Node) bool {
	_, isIRI := node.(IRI)
	return isIRI
}

// IsLiteral returns true if the given node is a literal node
func IsLiteral(node Node) bool {
	_, isLiteral := node.(Literal)
	return isLiteral
}

var patternInteger = regexp.MustCompile(`^[\-+]?\d+$`)
var patternDouble = regexp.MustCompile(`^(\+|-)?(\d+(\.\d*)?|\.\d+)([Ee](\+|-)?\d+)?$`)

// RdfToObject converts an RDF triple object to a JSON-LD object.
func RdfToObject(n Node, useNativeTypes bool) (map[string]interface{}, error) {
	// If value is an an IRI or a blank node identifier, return a new
	// JSON object consisting
	// of a single member @id whose value is set to value.
	if IsIRI(n) || IsBlankNode(n) {
		return map[string]interface{}{
			"@id": n.GetValue(),
		}, nil
	}

	literal := n.(Literal)

	// convert literal object to JSON-LD
	rval := map[string]interface{}{
		"@value": literal.GetValue(),
	}

	// add language
	if literal.Language != "" {
		rval["@language"] = literal.Language
	} else {
		// add datatype
		datatype := literal.Datatype
		value := literal.Value
		if useNativeTypes {
			// use native datatypes for certain xsd types
			switch datatype {
			case XSDString:
				// prevent default case from matching, i.e. prevent adding @type for xsd:string
			case XSDBoolean:
				switch value {
				case "true":
					rval["@value"] = true
				case "false":
					rval["@value"] = false
				default:
					// do not replace the value but add the boolean type
					rval["@type"] = datatype
				}
			case XSDInteger: // http://www.w3.org/TR/xmlschema11-2/#integer
				if patternInteger.MatchString(value) {
					i, err := strconv.ParseInt(value, 10, 64)
					if err != nil {
						return nil, NewJsonLdError(ParseError, nil)
					}
					rval["@value"] = i
				}
			case XSDDouble, XSDFloat: // http://www.w3.org/TR/xmlschema11-2/#nt-doubleRep
				if patternDouble.MatchString(value) {
					d, err := strconv.ParseFloat(value, 64)
					if err != nil {
						return nil, NewJsonLdError(ParseError, nil)
					}
					// ParseFloat successfully parses strings like "NaN", "Inf", and "-Inf" without returning an error
					if !math.IsNaN(d) && !math.IsInf(d, 0) {
						rval["@value"] = d
					}
				}
			default:
				// do not add xsd:string type
				rval["@type"] = datatype
			}
		} else if datatype != XSDString {
			rval["@type"] = datatype
		}
	}

	return rval, nil
}

// objectToRDF converts a JSON-LD value object to an RDF literal or a JSON-LD string or
// node object to an RDF resource. The result is nil if there is no RDF for it, or an error if strict is true.
func objectToRDF(item interface{}, issuer *IdentifierIssuer, graphName string, triples []*Quad, strict bool, work *workCounter) (Node, []*Quad, error) {
	if err := work.spend(workPerObject); err != nil {
		return nil, nil, err
	}

	// convert value object to RDF
	if IsValue(item) {
		itemMap := item.(map[string]interface{})
		value := itemMap["@value"]
		datatype := itemMap["@type"]

		if text, isString := value.(string); datatype == RDFJSONLiteral && isString {
			// The text has the lexical form already, but this was canonicalized before, so the result stays the same.
			// Only an object or array can be canonicalized, as JSON text.
			if err := checkJSONText(text, work); err != nil {
				return nil, nil, err
			}
			canonicalJSON, err := jsoncanonicalizer.Transform([]byte(text))
			if err != nil {
				return nil, nil, NewJsonLdError(InvalidValueObjectValue, fmt.Errorf("invalid JSON literal: %w", err))
			}
			return NewLiteral(string(canonicalJSON), RDFJSONLiteral, ""), triples, nil
		} else if datatype == "@json" || datatype == RDFJSONLiteral {
			canonicalJSON, err := canonicalizeJSON(value, work)
			if err != nil {
				return nil, nil, err
			}
			return NewLiteral(canonicalJSON, RDFJSONLiteral, ""), triples, nil
		}

		// convert to XSD datatypes as appropriate
		booleanVal, isBool := value.(bool)
		floatVal, isFloat := value.(float64)

		if !isBool && !isFloat {
			// if document was created using a standard JSON decoder from json package
			// we need to be careful with float and integer representations.
			// If the client code sets UseNumber() property of json.Decoder
			// (see https://golang.org/pkg/encoding/json/#Decoder.UseNumber )
			// the logic above for discovering floats and integers will fail
			// because they would be represented as json.Number and not float64.
			// The code below takes care of it so it doesn't matter
			// how the document was decoded from JSON.
			if number, isNumber := value.(json.Number); isNumber {
				var floatErr error
				floatVal, floatErr = number.Float64()
				isFloat = floatErr == nil
			}
		}

		isInteger := isFloat && floatVal == float64(int64(floatVal))

		datatypeStr, _ := datatype.(string)
		if isBool || isFloat {
			// convert to XSD datatype
			if isBool {
				if datatype == nil {
					return NewLiteral(strconv.FormatBool(booleanVal), XSDBoolean, ""), triples, nil
				} else {
					return NewLiteral(strconv.FormatBool(booleanVal), datatypeStr, ""), triples, nil
				}
			} else if (isFloat && !isInteger) || XSDDouble == datatypeStr {
				canonicalDouble := GetCanonicalDouble(floatVal)
				if datatype == nil {
					return NewLiteral(canonicalDouble, XSDDouble, ""), triples, nil
				} else {
					return NewLiteral(canonicalDouble, datatypeStr, ""), triples, nil
				}
			} else {
				if datatype == nil {
					return NewLiteral(fmt.Sprintf("%d", int64(floatVal)), XSDInteger, ""), triples, nil
				} else {
					return NewLiteral(fmt.Sprintf("%d", int64(floatVal)), datatype.(string), ""), triples, nil
				}
			}
		}

		text, isString := value.(string)
		if !isString {
			return nil, nil, NewJsonLdError(InvalidValueObjectValue, "@value must be a string, number, boolean or null")
		}
		if langVal, hasLang := itemMap["@language"]; hasLang {
			language, isString := langVal.(string)
			if !isString {
				return nil, nil, NewJsonLdError(InvalidLanguageTaggedString, "@language value must be a string")
			}
			if datatype == nil {
				datatypeStr = RDFLangString
			}
			return NewLiteral(text, datatypeStr, language), triples, nil
		} else if datatype == nil {
			datatypeStr = XSDString
		}
		return NewLiteral(text, datatypeStr, ""), triples, nil
	} else if IsList(item) {
		// if item is a list object, initialize list_results as an empty array,
		// and object to the result of the List Conversion algorithm, passing
		// the value associated with the @list key from item and list_results.
		return parseList(item.(map[string]interface{})["@list"].([]interface{}), issuer, graphName, triples, strict, work)
	} else {
		// convert string/node object to RDF
		var id string
		if itemMap, isMap := item.(map[string]interface{}); isMap {
			id = itemMap["@id"].(string)
			if work.isRelativeIri(id) {
				if strict {
					return nil, nil, withoutRDF("reference to node", id)
				}
				return nil, triples, nil
			}
		} else {
			id = item.(string)
		}
		if strings.Index(id, "_:") == 0 {
			// NOTE: once again no need to rename existing blank nodes
			return NewBlankNode(id), triples, nil
		} else {
			return NewIRI(id), triples, nil
		}
	}
}

// maxJSONDepth is how deep the JSON text of a literal can be nested. The JSON decoder of Go has the same limit.
const maxJSONDepth = 10_000

// checkJSONText counts the work to canonicalize a JSON text, and returns an error if it is nested too deep.
func checkJSONText(text string, work *workCounter) error {
	if err := work.spend(2 * len(text)); err != nil {
		return err
	}
	depth := jsonTextDepth(text)
	if depth > maxJSONDepth {
		return NewJsonLdError(InvalidValueObjectValue,
			fmt.Sprintf("invalid JSON literal: nested deeper than %d levels", maxJSONDepth))
	}
	// the result of every object and array is copied into the one that contains it
	return work.spend(depth * scanWork(len(text)))
}

// jsonTextDepth returns how deep the objects and arrays in a JSON text are nested. The text can be invalid.
func jsonTextDepth(text string) int {
	depth, deepest := 0, 0
	inString := false
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case inString && c == '\\':
			i++ // skip the escaped character, which can be a quote
		case c == '"':
			inString = !inString
		case inString:
		case c == '[' || c == '{':
			depth++
			deepest = max(deepest, depth)
		case c == ']' || c == '}':
			depth--
		}
	}
	return deepest
}

// canonicalizeJSON converts a JSON value to its canonical lexical form,
// see https://www.rfc-editor.org/rfc/rfc8785
func canonicalizeJSON(value interface{}, work *workCounter) (string, error) {
	// the result of every object and array is copied into the one that contains it
	size, depth := valueSize(value)
	if err := work.spend(2*size + size*depth/64); err != nil {
		return "", err
	}
	// jsoncanonicalizer only accepts objects and arrays, so put the value in an array
	serialized, err := json.Marshal([]interface{}{value})
	if err != nil {
		return "", NewJsonLdError(InvalidValueObjectValue, fmt.Errorf("invalid JSON literal: %w", err))
	}
	canonical, err := jsoncanonicalizer.Transform(serialized)
	if err != nil {
		return "", NewJsonLdError(InvalidValueObjectValue, fmt.Errorf("invalid JSON literal: %w", err))
	}
	return string(canonical[1 : len(canonical)-1]), nil
}

func parseList(list []interface{}, issuer *IdentifierIssuer, graphName string, triples []*Quad, strict bool, work *workCounter) (Node, []*Quad, error) {

	var res Node
	var last interface{}

	// is result is the head of the list?
	if len(list) > 0 {
		last = list[len(list)-1]
		res = NewBlankNode(issuer.GetId(""))
	} else {
		res = nilIRI
	}
	subj := res

	var obj Node
	var err error
	for i := 0; i < len(list)-1; i++ {
		obj, triples, err = objectToRDF(list[i], issuer, graphName, triples, strict, work)
		if err != nil {
			return nil, nil, err
		}
		next := NewBlankNode(issuer.GetId(""))
		if obj != nil {
			triples = append(triples, NewQuad(subj, first, obj, graphName))
		}
		triples = append(triples, NewQuad(subj, rest, next, graphName))
		subj = next
	}

	// tail of list
	if last != nil {
		obj, triples, err = objectToRDF(last, issuer, graphName, triples, strict, work)
		if err != nil {
			return nil, nil, err
		}
		if obj != nil {
			triples = append(triples, NewQuad(subj, first, obj, graphName))
		}
		triples = append(triples, NewQuad(subj, rest, nilIRI, graphName))
	}

	return res, triples, nil
}
