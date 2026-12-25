package container

import "github.com/hoppermq/hopper/pkg/domain"

// UpdateContainerState will update the container state to a new state.
func (mgr *Manager) UpdateContainerState(
	containerID domain.ID,
	newState domain.ContainerState,
) {
	mgr.Containers[containerID].SetState(newState)
}
