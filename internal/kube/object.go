// Package kube defines the small, private subset of Kubernetes objects needed
// for local analysis. Never serialize these types to a report or provider.
package kube

// Object contains the fields needed for local analysis of one Kubernetes resource.
type Object struct {
	APIVersion  string     `json:"apiVersion"`
	Kind        string     `json:"kind"`
	Metadata    Metadata   `json:"metadata"`
	Spec        Spec       `json:"spec,omitzero"`
	Status      Status     `json:"status,omitzero"`
	AddressType string     `json:"addressType,omitempty"`
	Endpoints   []Endpoint `json:"endpoints,omitempty"`
	Ports       []Port     `json:"ports,omitempty"`
}

// Metadata identifies an object and its labels and ownership within the input.
type Metadata struct {
	Generation        int64             `json:"generation,omitempty"`
	Namespace         string            `json:"namespace,omitempty"`
	Name              string            `json:"name,omitempty"`
	UID               string            `json:"uid,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	DeletionTimestamp string            `json:"deletionTimestamp,omitempty"`
	Owners            []Owner           `json:"ownerReferences,omitempty"`
}

// Owner links a dependent resource to its controller by UID.
type Owner struct {
	Controller bool   `json:"controller,omitempty"`
	UID        string `json:"uid,omitempty"`
}

// Spec holds selector, port and workload fields used by the inspector.
type Spec struct {
	NodeName   string         `json:"nodeName,omitempty"`
	Type       string         `json:"type,omitempty"`
	Selector   map[string]any `json:"selector,omitempty"`
	Publish    bool           `json:"publishNotReadyAddresses,omitempty"`
	Ports      []Port         `json:"ports,omitempty"`
	Containers []Container    `json:"containers,omitempty"`
	Init       []Container    `json:"initContainers,omitempty"`
	Replicas   *int           `json:"replicas,omitempty"`
	Template   struct {
		Metadata Metadata `json:"metadata,omitzero"`
	} `json:"template,omitzero"`
}

// Status captures Pod health and workload replica counts.
type Status struct {
	Observed   int64             `json:"observedGeneration,omitempty"`
	Regular    []ContainerStatus `json:"containerStatuses,omitempty"`
	Init       []ContainerStatus `json:"initContainerStatuses,omitempty"`
	Phase      string            `json:"phase,omitempty"`
	Conditions []Condition       `json:"conditions,omitempty"`
	Desired    *int              `json:"desiredNumberScheduled,omitempty"`
	Replicas   *int              `json:"replicas,omitempty"`
}

// Condition represents one named Kubernetes status condition.
type Condition struct {
	Reason string `json:"reason,omitempty"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

// Container retains ports and the restart policy used to identify sidecars.
type Container struct {
	Restart string `json:"restartPolicy,omitempty"`
	Ports   []Port `json:"ports,omitempty"`
}

// Port represents a Service, container or EndpointSlice port.
type Port struct {
	Name          string `json:"name,omitempty"`
	Protocol      string `json:"protocol,omitempty"`
	Target        any    `json:"targetPort,omitempty"`
	Number        *int   `json:"port,omitempty"`
	ContainerPort int    `json:"containerPort,omitempty"`
}

// Endpoint retains readiness signals and the target reference without addresses.
type Endpoint struct {
	Conditions struct {
		Ready       *bool `json:"ready,omitempty"`
		Serving     *bool `json:"serving,omitempty"`
		Terminating *bool `json:"terminating,omitempty"`
	} `json:"conditions,omitzero"`
	Target struct {
		Kind string `json:"kind,omitempty"`
		UID  string `json:"uid,omitempty"`
	} `json:"targetRef,omitzero"`
}

// ContainerStatus excludes names, messages, image references and container IDs.
type ContainerStatus struct {
	Ready    *bool          `json:"ready,omitempty"`
	Restarts int32          `json:"restartCount,omitempty"`
	State    ContainerState `json:"state,omitzero"`
	Last     ContainerState `json:"lastState,omitzero"`
}

// ContainerState includes just enough information to separate history from current symptoms.
type ContainerState struct {
	Waiting *struct {
		Reason string `json:"reason"`
	} `json:"waiting,omitempty"`
	Terminated *struct {
		Reason   string `json:"reason"`
		ExitCode *int32 `json:"exitCode,omitempty"`
	} `json:"terminated,omitempty"`
}
