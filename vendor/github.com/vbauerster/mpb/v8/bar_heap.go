package mpb

import "container/heap"

var _ heap.Interface = (*barHeap)(nil)

type barHeap []*Bar

func (s barHeap) Len() int { return len(s) }

// it's a reversed Less same as sort.Reverse(sort.Interface) would do
// becasuse we need greater priority item to pop first
func (s barHeap) Less(i, j int) bool {
	return s[j].priority < s[i].priority
}

func (s barHeap) Swap(i, j int) {
	s[i], s[j] = s[j], s[i]
	s[i].index = i
	s[j].index = j
}

func (h *barHeap) Push(x any) {
	item := x.(*Bar)
	item.index = h.Len()
	*h = append(*h, item)
}

func (h *barHeap) Pop() any {
	old := *h
	n := old.Len()
	item := old[n-1]
	old[n-1] = nil  // don't stop the GC from reclaiming the item eventually
	item.index = -1 // for safety
	*h = old[0 : n-1]
	return item
}
