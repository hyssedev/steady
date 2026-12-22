package scheduler

type monitorHeap []*scheduledMonitor

func (mh *monitorHeap) Len() int {
	return len(*mh)
}

func (mh *monitorHeap) Less(i, j int) bool {
	return (*mh)[i].nextCheck.Before((*mh)[j].nextCheck)
}

func (mh *monitorHeap) Swap(i, j int) {
	(*mh)[i], (*mh)[j] = (*mh)[j], (*mh)[i]
}

func (mh *monitorHeap) Push(x any) {
	m, ok := x.(*scheduledMonitor)
	if !ok {
		return
	}

	*mh = append(*mh, m)
}

func (mh *monitorHeap) Pop() any {
	old := *mh
	n := len(old)
	last := old[n-1]
	old[n-1] = nil
	*mh = old[:n-1]

	return last
}
