//go:build linux || freebsd

package integration

import (
	"encoding/json"
	"strconv"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.podman.io/podman/v6/pkg/domain/entities"
	. "go.podman.io/podman/v6/test/utils"
)

var _ = Describe("podman system df", func() {
	It("podman system df", func() {
		podmanTest.PodmanExitCleanly("create", ALPINE)

		// run two containers with volumes to create something in the volume
		podmanTest.PodmanExitCleanly("run", "-v", "data1:/data", "--name", "container1", BB, "sh", "-c", "echo test > /data/1")

		podmanTest.PodmanExitCleanly("run", "-v", "data2:/data", "--name", "container2", BB, "sh", "-c", "echo test > /data/1")

		// remove one container, we keep the volume
		podmanTest.PodmanExitCleanly("rm", "container2")

		session := podmanTest.PodmanExitCleanly("images", "-q")
		totImages := strconv.Itoa(len(session.OutputToStringArray()))

		session = podmanTest.PodmanExitCleanly("system", "df")
		Expect(session.OutputToStringArray()).To(HaveLen(4))
		images := strings.Fields(session.OutputToStringArray()[1])
		containers := strings.Fields(session.OutputToStringArray()[2])
		volumes := strings.Fields(session.OutputToStringArray()[3])
		Expect(images[1]).To(Equal(totImages), "total images expected")
		Expect(containers[1]).To(Equal("2"), "total containers expected")
		Expect(volumes[2]).To(Equal("2"), "total volumes expected")
		Expect(volumes[6]).To(Equal("(50%)"), "percentage usage expected")

		podmanTest.PodmanExitCleanly("rm", "container1")
		session = podmanTest.PodmanExitCleanly("system", "df")
		volumes = strings.Fields(session.OutputToStringArray()[3])
		// percentages on volumes were being calculated incorrectly. Make sure we only report 100% and not above
		Expect(volumes[6]).To(Equal("(100%)"), "percentage usage expected")
	})

	It("podman system df image with no tag", func() {
		podmanTest.AddImageToRWStore(ALPINE)
		podmanTest.PodmanExitCleanly("create", ALPINE)

		podmanTest.PodmanExitCleanly("image", "untag", ALPINE)

		podmanTest.PodmanExitCleanly("system", "df")
	})

	It("podman system df --format \"{{ json . }}\"", func() {
		podmanTest.PodmanExitCleanly("create", ALPINE)

		session := podmanTest.PodmanExitCleanly("system", "df", "--format", "{{ json . }}")
		Expect(session.OutputToString()).To(ContainSubstring("Size"))
		Expect(session.OutputToString()).To(ContainSubstring("Reclaimable"))

		// Note: {{ json . }} returns one json object per line, this matches docker!
		for i, out := range session.OutputToStringArray() {
			Expect(out).To(BeValidJSON(), "line %d failed to be parsed", i)
		}
	})

	It("podman system df --format with --verbose", func() {
		session := podmanTest.PodmanExitCleanly("create", "--name", "df-format-container", "--volume", "df-format-volume:/data", ALPINE)
		containerID := session.OutputToString()

		for _, format := range []string{"json", "{{json .}}", "{{ json . }}"} {
			session = podmanTest.PodmanExitCleanly("system", "df", "--format", format, "--verbose")
			var result entities.SystemDfReport
			Expect(json.Unmarshal([]byte(session.OutputToString()), &result)).To(Succeed())
			Expect(result.Images).NotTo(BeEmpty())
			Expect(result.Containers).To(ContainElement(HaveField("ContainerID", containerID)))
			Expect(result.Volumes).To(ContainElement(HaveField("VolumeName", "df-format-volume")))
		}

		session = podmanTest.PodmanExitCleanly("system", "df", "--verbose", "--format", "{{json .Images}}")
		var images []struct {
			ID          string
			VirtualSize string
		}
		Expect(json.Unmarshal([]byte(session.OutputToString()), &images)).To(Succeed())
		Expect(images).NotTo(BeEmpty())
		for _, image := range images {
			Expect(image.ID).To(HavePrefix("sha256:"))
			Expect(image.VirtualSize).NotTo(BeEmpty())
		}

		session = podmanTest.PodmanExitCleanly("system", "df", "--verbose", "--format", "{{range .Containers}}{{.Names}}{{end}}")
		Expect(session.OutputToString()).To(ContainSubstring("df-format-container"))

		session = podmanTest.PodmanExitCleanly("system", "df", "--verbose")
		Expect(session.OutputToString()).To(ContainSubstring("Images space usage:"))
		Expect(session.OutputToString()).To(ContainSubstring("Containers space usage:"))
		Expect(session.OutputToString()).To(ContainSubstring("Local Volumes space usage:"))
	})

	It("podman system df --format json", func() {
		podmanTest.PodmanExitCleanly("create", ALPINE)

		session := podmanTest.PodmanExitCleanly("system", "df", "--format", "json")
		Expect(session.OutputToString()).To(ContainSubstring("Size"))
		Expect(session.OutputToString()).To(ContainSubstring("Reclaimable"))
		Expect(session.OutputToString()).To(BeValidJSON())
	})
})
