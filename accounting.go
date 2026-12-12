//go:build darwin

package main

type VolumeUsage struct {
	Volume
	Scanned    int64  `json:"scanned"`
	Difference int64  `json:"difference"`
	State      string `json:"state"`
	Issues     int64  `json:"issues"`
	NodeID     uint32 `json:"nodeID"`
}
type ContainerUsage struct {
	Container
	VolumeUsed int64 `json:"volumeUsed"`
	Difference int64 `json:"difference"`
	Complete   bool  `json:"complete"`
}
type Accounting struct {
	Volumes    []VolumeUsage    `json:"volumes"`
	Containers []ContainerUsage `json:"containers"`
}

// Caller holds the app lock. File block counts are comparisons, not additive
// subdivisions of APFS physical space (clones and snapshots share blocks).
func (a *app) accounting() Accounting {
	result := Accounting{Volumes: []VolumeUsage{}, Containers: []ContainerUsage{}}
	for _, v := range a.report.Volumes {
		u := VolumeUsage{Volume: v, State: "pending"}
		if v.Path == "" {
			u.State = "unmounted"
		} else {
			for _, id := range a.nodes[0].Children {
				n := a.nodes[id]
				if n.Path != v.Path {
					continue
				}
				u.Scanned = n.Allocated
				u.State = n.State
				u.Issues = n.Issues
				u.NodeID = id
				if (a.state == "done" || a.state == "cancelled" || a.state == "error") && u.State == "scanning" {
					u.State = "cancelled"
				}
				break
			}
		}
		u.Difference = v.Used - u.Scanned
		result.Volumes = append(result.Volumes, u)
	}
	for _, c := range a.report.Containers {
		u := ContainerUsage{Container: c, Complete: true}
		for _, v := range a.report.Volumes {
			if v.Container == c.Name {
				u.VolumeUsed += v.Used
				u.Complete = u.Complete && v.UsedKnown
			}
		}
		u.Difference = c.Capacity - c.Free - u.VolumeUsed
		result.Containers = append(result.Containers, u)
	}
	return result
}
