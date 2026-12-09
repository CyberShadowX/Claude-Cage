package guestprofile

import (
	"reflect"
	"testing"
)

func TestHardwareBackendsSelectANGLEAndZeroCopy(t *testing.T) {
	for _, tc := range []struct {
		backend string
		angle   string
	}{
		{"metal", "metal"},
		{"d3d11", "d3d11"},
		{"vulkan", "vulkan"},
		{"opengl", "gl"},
	} {
		got := (&Profile{Options: Options{GraphicsBackend: tc.backend}}).GraphicsFlags()
		want := []string{"--use-gl=angle", "--use-angle=" + tc.angle, "--enable-zero-copy"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s flags = %v, want %v", tc.backend, got, want)
		}
	}
}

func TestAutomaticAndSoftwareGraphicsDoNotForceGPUFlags(t *testing.T) {
	for _, p := range []*Profile{nil, {}, {Options: Options{GraphicsBackend: "auto"}}} {
		if flags := p.GraphicsFlags(); len(flags) != 0 {
			t.Fatalf("automatic profile returned explicit flags: %v", flags)
		}
	}
	got := (&Profile{Options: Options{GraphicsBackend: "software"}}).GraphicsFlags()
	want := []string{"--use-gl=angle", "--use-angle=swiftshader"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("software flags = %v, want %v", got, want)
	}
}

func TestVenusAutomaticGraphicsUsesVulkan(t *testing.T) {
	for _, tc := range []struct {
		webgl, backend string
		want           []string
	}{
		{"native", "", []string{"--use-gl=angle", "--use-angle=vulkan", "--enable-zero-copy"}},
		{"native", "auto", []string{"--use-gl=angle", "--use-angle=vulkan", "--enable-zero-copy"}},
		{"native", "opengl", []string{"--use-gl=angle", "--use-angle=gl", "--enable-zero-copy"}},
		{"disabled", "auto", nil},
	} {
		profile := &Profile{Options: Options{GPUBackend: "venus", WebGL: tc.webgl, GraphicsBackend: tc.backend}}
		if got := profile.GraphicsFlags(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("WebGL %q with backend %q returned %v, want %v", tc.webgl, tc.backend, got, tc.want)
		}
	}
}
