// SPDX-FileCopyrightText: Copyright 2015-2025 go-swagger maintainers
// SPDX-License-Identifier: Apache-2.0

package diff

// DefaultResponse is the value of [DifferenceLocation].Response for the default response of an operation.
const DefaultResponse = -1

// DifferenceLocation indicates where the difference occurs.
//
// Response is a status code, [DefaultResponse], or 0 when the difference is not in a response.
type DifferenceLocation struct {
	URL      string `json:"url"`
	Method   string `json:"method,omitempty"`
	Response int    `json:"response,omitempty"`
	Node     *Node  `json:"node,omitempty"`
}

// AddNode returns a copy of this location with the leaf node added.
func (dl DifferenceLocation) AddNode(node *Node) DifferenceLocation {
	newLoc := dl

	if newLoc.Node != nil {
		newLoc.Node = newLoc.Node.Copy()
		newLoc.Node.AddLeafNode(node)
	} else {
		newLoc.Node = node
	}
	return newLoc
}
