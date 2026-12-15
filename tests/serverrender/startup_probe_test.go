package serverrender

import (
	"testing"
)

// sharkoContainerOf finds the container named "sharko" in the Deployment that
// runs the Sharko image.
func sharkoContainerOf(t *testing.T, objects []k8sObject) *container {
	t.Helper()
	for i := range objects {
		if objects[i].Kind != "Deployment" {
			continue
		}
		for _, spec := range podSpecs([]k8sObject{objects[i]}) {
			if !spec.runsSharko() {
				continue
			}
			for j := range spec.Containers {
				if spec.Containers[j].Name == "sharko" {
					return &spec.Containers[j]
				}
			}
		}
	}
	t.Fatal("no Deployment with a container named 'sharko' in the render")
	return nil
}

// TestSharkoHasAStartupProbeByDefault pins the chart's default startupProbe
// (v4.2.1). Without it, the liveness probe started counting 5 seconds after
// the container started and killed the pod after three misses, about 35
// seconds in. On a slow company proxy Sharko needed longer than that before
// its port opened, so a new pod was killed again and again and never started
// (RC-420, finding 1). The startupProbe holds the liveness probe back for up
// to 3 minutes and passes the moment the port answers.
//
// Break-test: delete startupProbe from charts/sharko/values.yaml and this
// test fails.
func TestSharkoHasAStartupProbeByDefault(t *testing.T) {
	c := sharkoContainerOf(t, renderServerChart(t))

	sp := c.StartupProbe
	if sp == nil {
		t.Fatal("the Sharko container has no startupProbe by default — a slow start is killed by the liveness probe")
	}
	if sp.HTTPGet == nil || sp.HTTPGet.Path != "/api/v1/health" || sp.HTTPGet.Port != "http" {
		t.Fatalf("startupProbe must call /api/v1/health on the http port, got %+v", sp.HTTPGet)
	}
	if got := sp.PeriodSeconds * sp.FailureThreshold; got != 180 {
		t.Fatalf("startupProbe gives Sharko %d s to start (period %d x failures %d), want 180 s (3 minutes)",
			got, sp.PeriodSeconds, sp.FailureThreshold)
	}
	if sp.PeriodSeconds != 5 {
		t.Errorf("startupProbe.periodSeconds = %d, want 5 (so a healthy pod is seen within 5 s)", sp.PeriodSeconds)
	}

	// The liveness probe is unchanged: the startupProbe only holds it back.
	lp := c.LivenessProbe
	if lp == nil {
		t.Fatal("the Sharko container lost its livenessProbe")
	}
	if lp.HTTPGet == nil || lp.HTTPGet.Path != "/api/v1/health" ||
		lp.InitialDelaySeconds != 5 || lp.PeriodSeconds != 10 || lp.TimeoutSeconds != 3 || lp.FailureThreshold != 3 {
		t.Fatalf("livenessProbe changed: %+v (want /api/v1/health, delay 5, period 10, timeout 3, failures 3)", lp)
	}
	if c.ReadinessProbe == nil {
		t.Fatal("the Sharko container lost its readinessProbe")
	}
}

// TestSharkoStartupProbeCanBeSwitchedOff: the values comment says
// `startupProbe: null` switches it off. Pin that it does.
func TestSharkoStartupProbeCanBeSwitchedOff(t *testing.T) {
	c := sharkoContainerOf(t, renderServerChart(t, "--set", "startupProbe=null"))
	if c.StartupProbe != nil {
		t.Fatalf("startupProbe=null still rendered a startupProbe: %+v", c.StartupProbe)
	}
	if c.LivenessProbe == nil {
		t.Fatal("switching off the startupProbe also removed the livenessProbe")
	}
}
