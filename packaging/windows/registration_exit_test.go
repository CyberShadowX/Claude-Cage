package windows

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The installer and UpdateInstaller share one exit code. Exit 2 rolls an
// automatic update back; this code means the new files stay and registration
// did not finish.
func TestUpdateKeepsFilesWhenRegistrationIsIncomplete(t *testing.T) {
	codes, err := os.ReadFile("installer-exit-codes.nsh")
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?m)^!define CAGE_EXIT_REGISTRATION_INCOMPLETE (\d+)\s*$`).FindStringSubmatch(string(codes))
	if match == nil {
		t.Fatal("installer-exit-codes.nsh does not define one registration exit code")
	}
	code, err := strconv.Atoi(match[1])
	if err != nil || code == 0 || code == 2 {
		t.Fatalf("registration exit code %q collides with success or rollback", match[1])
	}

	script, err := os.ReadFile("Cage.nsi")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), `!include "installer-exit-codes.nsh"`) {
		t.Fatal("the installer does not compile the shared exit code")
	}
	section := sectionBody(t, string(script), `Section "Cage" Main`)
	registration := strings.Index(section, `InstallPhase "registering_installation"`)
	if registration < 0 {
		t.Fatal("missing registering_installation")
	}
	reg := section[registration:]
	update := strings.Index(reg, `$UpdateMode == 1`)
	shared := strings.Index(reg, `SetErrorLevel ${CAGE_EXIT_REGISTRATION_INCOMPLETE}`)
	fresh := strings.Index(reg, "SetErrorLevel 2")
	abort := strings.Index(reg, `Abort "$(CageSetupRegistration)"`)
	if update < 0 || shared < update || fresh < shared || abort < fresh {
		t.Fatal("/UPDATE must exit with the shared registration code and a first install must still exit 2")
	}

	updater, err := os.ReadFile("../../desktop/windows/UpdateInstaller.cs")
	if err != nil {
		t.Fatal(err)
	}
	text := string(updater)
	accept := strings.Index(text, "InstallerExit.PublishedWithIncompleteRegistration(installer.ExitCode)")
	reject := strings.Index(text, `throw new IOException($"Windows 安装程序未完成安装（退出码 {installer.ExitCode}）")`)
	if accept < 0 || reject < accept || !strings.Contains(text[accept:reject], "!registrationIncomplete") {
		t.Fatal("UpdateInstaller must keep a published update when registration is incomplete and still roll back every other installer failure")
	}

	for _, project := range []string{
		"../../desktop/windows/Cage.Windows.csproj",
		"../../desktop/windows.update-tests/UpdateFlow.csproj",
		"../../desktop/windows.tests/Cage.Windows.Tests.csproj",
	} {
		body, err := os.ReadFile(project)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), `installer-exit-codes.nsh" LogicalName="Cage.InstallerExitCodes.nsh"`) {
			t.Fatalf("%s does not embed the shared exit code", project)
		}
	}
}
