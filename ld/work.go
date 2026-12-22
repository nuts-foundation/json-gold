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

package ld

import (
	"errors"
	"strings"
)

// DefaultMaxWork is the limit that NewJsonLdOptions sets, see JsonLdOptions.MaxWork.
const DefaultMaxWork = 20_000_000

// ErrWorkLimitExceeded is returned when processing a document takes more work than JsonLdOptions.MaxWork.
// It is often wrapped in another error, so match it with errors.Is.
var ErrWorkLimitExceeded error = NewJsonLdError(WorkLimitExceeded, nil)

// Estimates of the work for common steps. One unit takes at most about 50 nanoseconds, and all other numbers
// that are passed to workCounter.spend have the same scale.
const (
	// workPerObject is the work to allocate and fill the result for one object, array or value
	workPerObject = 20
	// workPerKey is the work to sort, expand and store one key of an object
	workPerKey = 20
	// workPerTerm is the work to create one term definition
	workPerTerm = 20
	// workPerContext is the work to create a context
	workPerContext = 40
	// workPerCopiedTerm is the work to copy one term of a context.
	workPerCopiedTerm = 5
	// workPerInverseTerm is the work to add one term to the inverse context, which has several maps per term
	workPerInverseTerm = 100
	// workPerReference is the extra work to follow a reference from a context to another context, or from a term
	// definition to another one that isn't created yet.
	workPerReference = 500
	// workPerHash is the work to calculate the hash of a short text
	workPerHash = 10
)

// workCounter counts the work of one operation of JsonLdProcessor. All parts of the operation share it.
// An operation runs in one goroutine, so there is no need for a lock. A nil counter has no limit.
type workCounter struct {
	remaining int
}

// spend subtracts the given units of work from what is allowed. It returns ErrWorkLimitExceeded if there
// is not enough left, and then keeps returning it. So a function that can't return an error can ignore the
// result, as long as something after it calls spend again.
func (w *workCounter) spend(units int) error {
	if w == nil {
		return nil
	}
	if units > w.remaining || units < 0 { // negative after an overflow
		w.remaining = -1
	}
	if w.remaining < 0 {
		return ErrWorkLimitExceeded
	}
	w.remaining -= units
	return nil
}

// startWork starts counting the work of a new operation, unless it is part of an operation that already does.
// Only call it on options that were copied for the operation, as callers can share their options.
func (opt *JsonLdOptions) startWork() {
	if opt.work == nil && opt.MaxWork > 0 {
		opt.work = &workCounter{remaining: opt.MaxWork}
	}
}

// result returns the error to return from an operation. The limit goes before another error, as that can be a consequence
// of it.
func (w *workCounter) result(err error) error {
	if limitErr := w.spend(0); limitErr != nil && !errors.Is(err, ErrWorkLimitExceeded) {
		return limitErr
	}
	return err
}

// The functions below count the work of a function that parses or copies a text, so use them instead of that function.
// They can't return an error, but the next call of spend does. If there is no work left, they do nothing.

func (w *workCounter) isAbsoluteIri(value string) bool {
	return w.spend(textWork(len(value))) == nil && IsAbsoluteIri(value)
}

func (w *workCounter) isRelativeIri(value string) bool {
	return w.spend(textWork(len(value))) == nil && IsRelativeIri(value)
}

func (w *workCounter) resolve(baseURI, pathToResolve string) string {
	if baseURI == "" {
		return pathToResolve
	}
	if w.spend(1+len(baseURI)+len(pathToResolve)) != nil {
		return ""
	}
	return Resolve(baseURI, pathToResolve)
}

func (w *workCounter) removeBase(baseURI, iri string) string {
	// this uses a complex regular expression
	if w.spend(4*(len(baseURI)+len(iri))) != nil {
		return ""
	}
	return RemoveBase(baseURI, iri)
}

func (w *workCounter) toLower(value string) string {
	if w.spend(textWork(len(value))) != nil {
		return ""
	}
	return strings.ToLower(value)
}

func (w *workCounter) concat(texts ...string) string {
	length := 0
	for _, text := range texts {
		length += len(text)
	}
	if w.spend(textWork(length)) != nil {
		return ""
	}
	return strings.Join(texts, "")
}

// textWork returns the work to create or parse texts with the given total length.
func textWork(length int) int {
	return 1 + length/8
}

// scanWork returns the work to compare, search or look up texts with the given total length.
func scanWork(length int) int {
	return 1 + length/64
}

// valueSize returns the size of the texts, objects and arrays in a JSON value, and how deep it is nested.
func valueSize(value interface{}) (size, depth int) {
	switch v := value.(type) {
	case string:
		// some characters are written with an escape sequence of up to 6 characters
		return len(v) + 6*escapedCharacters(v), 0
	case []interface{}:
		for _, item := range v {
			s, d := valueSize(item)
			size += s + 4
			depth = max(depth, d)
		}
		return size, depth + 1
	case map[string]interface{}:
		for key, item := range v {
			s, d := valueSize(item)
			size += s + len(key) + 4
			depth = max(depth, d)
		}
		return size, depth + 1
	default:
		return 4, 0
	}
}

// termWork returns the work to create a term definition, without its scoped context as that is processed later.
func termWork(term string, definition interface{}) int {
	length := len(term)
	addValue := func(value interface{}) {
		switch v := value.(type) {
		case string:
			length += len(v)
		case []interface{}:
			length += 8 * len(v)
		}
	}
	addValue(definition)
	if expanded, isMap := definition.(map[string]interface{}); isMap {
		for _, value := range expanded {
			addValue(value)
		}
	}
	return workPerTerm + textWork(length)
}

// valueWork returns the work to add a value in expanded form to a node, see nodeValues.add. It is compared with a few
// other values, or a key is created for the index.
func valueWork(value interface{}) int {
	length, size := 0, 0
	if object, isObject := value.(map[string]interface{}); isObject {
		for _, part := range object {
			if text, isText := part.(string); isText {
				length += len(text)
			}
		}
		switch literal := object["@value"].(type) {
		case map[string]interface{}, []interface{}:
			size, _ = valueSize(literal)
		}
	} else if text, isText := value.(string); isText {
		length = len(text)
	}
	return workPerKey + textWork(length) + 2*size
}

// quadWork returns the work to write a quad as a line of N-Quads, and to calculate the hash of the lines for each of
// its blank nodes.
func quadWork(quad *Quad) int {
	length, escapes := 0, 0
	for _, node := range []Node{quad.Subject, quad.Predicate, quad.Object, quad.Graph} {
		if node != nil {
			length += len(node.GetValue())
			escapes += escapedCharacters(node.GetValue())
		}
		if literal, isLiteral := node.(Literal); isLiteral {
			length += len(literal.Datatype) + len(literal.Language)
		}
	}
	return 2 * (workPerObject + textWork(length) + escapes)
}

// escapedCharacters returns the number of characters in a text that are written with an escape sequence in N-Quads or
// JSON.
func escapedCharacters(text string) int {
	result := 0
	for i := 0; i < len(text); i++ {
		if c := text[i]; c < 0x20 || c == '"' || c == '\\' {
			result++
		}
	}
	return result
}
