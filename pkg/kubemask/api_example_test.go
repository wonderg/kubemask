package kubemask_test

import (
	"fmt"
	"strings"

	"github.com/wonderg/kubemask/pkg/kubemask"
)

func ExampleReproduce() {
	const input = `apiVersion: v1
kind: Service
metadata: {namespace: garden, name: orchard}
spec:
  selector: {app: orchard}
---
apiVersion: v1
kind: Pod
metadata:
  namespace: garden
  name: orchard-1
  labels: {app: meadow}
`
	pair, err := kubemask.Reproduce(strings.NewReader(input), kubemask.Options{})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("Mismatch produced:", pair.Mismatch != "")
	fmt.Println("Control produced:", pair.Control != "")
	// Output:
	// Mismatch produced: true
	// Control produced: true
}

func ExampleInspect() {
	const input = `apiVersion: v1
kind: Service
metadata: {namespace: garden, name: orchard}
spec:
  selector: {app: orchard}
---
apiVersion: v1
kind: Pod
metadata:
  namespace: garden
  name: orchard-1
  labels: {app: orchard}
---
apiVersion: v1
kind: Pod
metadata: {namespace: garden, name: meadow-1, labels: {app: meadow}}
`
	report, err := kubemask.Inspect(strings.NewReader(input), "garden/orchard")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("Pods examined:", report.Selection.PodsExamined)
	fmt.Println("Pods selected:", report.Selection.Matched)
	// Output:
	// Pods examined: 2
	// Pods selected: 1
}

func ExampleDiagnose() {
	const input = `apiVersion: v1
kind: Service
metadata: {namespace: garden, name: orchard}
spec:
  selector: {app: orchard}
---
apiVersion: v1
kind: Pod
metadata:
  namespace: garden
  name: orchard-1
  labels: {app: orchard}
status:
  containerStatuses:
    - name: web
      ready: false
      state:
        waiting: {reason: ImagePullBackOff}
`
	report, err := kubemask.Diagnose(strings.NewReader(input), "garden/orchard")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("Affected pods:", report.Diagnosis.AffectedPods)
	fmt.Println("Containers in image pull backoff:", report.Diagnosis.Regular.Waiting["ImagePullBackOff"])
	// Output:
	// Affected pods: 1
	// Containers in image pull backoff: 1
}
