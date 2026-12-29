package center

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func testExecutableMatchesHost(path string) (bool, string) {
	return executableMatchesPlatform(path, runtime.GOOS, runtime.GOARCH)
}

func executableMatchesPlatform(path, goos, goarch string) (bool, string) {
	f, err := os.Open(path)
	if err != nil {
		return false, fmt.Sprintf("open binary: %v", err)
	}
	var magic [4]byte
	n, err := io.ReadFull(f, magic[:])
	_ = f.Close()
	if err != nil || n < len(magic) {
		return false, fmt.Sprintf("binary header too short (%d bytes)", n)
	}
	switch {
	case bytes.Equal(magic[:], []byte{0x7f, 'E', 'L', 'F'}):
		if goos != "linux" {
			return false, fmt.Sprintf("ELF binary does not match host GOOS=%s", goos)
		}
		ef, err := elf.Open(path)
		if err != nil {
			return false, fmt.Sprintf("invalid ELF header: %v", err)
		}
		defer ef.Close()
		if ef.Class != elf.ELFCLASS64 || !elfMachineMatches(ef.Machine, goarch) {
			return false, fmt.Sprintf("ELF %s/%s does not match host GOARCH=%s", ef.Class, ef.Machine, goarch)
		}
		return true, ""
	case magic[0] == 'M' && magic[1] == 'Z':
		if goos != "windows" {
			return false, fmt.Sprintf("PE binary does not match host GOOS=%s", goos)
		}
		pf, err := pe.Open(path)
		if err != nil {
			return false, fmt.Sprintf("invalid PE header: %v", err)
		}
		defer pf.Close()
		if !peMachineMatches(pf.Machine, goarch) {
			return false, fmt.Sprintf("PE machine 0x%x does not match host GOARCH=%s", pf.Machine, goarch)
		}
		return true, ""
	case isMachOMagic(magic):
		if goos != "darwin" {
			return false, fmt.Sprintf("Mach-O binary does not match host GOOS=%s", goos)
		}
		if mf, err := macho.Open(path); err == nil {
			defer mf.Close()
			if !machoCPUMatches(mf.Cpu, goarch) {
				return false, fmt.Sprintf("Mach-O cpu %s does not match host GOARCH=%s", mf.Cpu, goarch)
			}
			return true, ""
		}
		ff, err := macho.OpenFat(path)
		if err != nil {
			return false, fmt.Sprintf("invalid Mach-O header: %v", err)
		}
		defer ff.Close()
		for _, a := range ff.Arches {
			if machoCPUMatches(a.Cpu, goarch) {
				return true, ""
			}
		}
		return false, fmt.Sprintf("Mach-O fat binary does not contain GOARCH=%s", goarch)
	default:
		return false, fmt.Sprintf("unrecognized executable magic %x", magic)
	}
}

func elfMachineMatches(m elf.Machine, goarch string) bool {
	return (goarch == "amd64" && m == elf.EM_X86_64) || (goarch == "arm64" && m == elf.EM_AARCH64)
}

func peMachineMatches(m uint16, goarch string) bool {
	return (goarch == "amd64" && m == pe.IMAGE_FILE_MACHINE_AMD64) || (goarch == "arm64" && m == pe.IMAGE_FILE_MACHINE_ARM64)
}

func machoCPUMatches(c macho.Cpu, goarch string) bool {
	return (goarch == "amd64" && c == macho.CpuAmd64) || (goarch == "arm64" && c == macho.CpuArm64)
}

func isMachOMagic(magic [4]byte) bool {
	switch magic {
	case [4]byte{0xfe, 0xed, 0xfa, 0xce},
		[4]byte{0xce, 0xfa, 0xed, 0xfe},
		[4]byte{0xfe, 0xed, 0xfa, 0xcf},
		[4]byte{0xcf, 0xfa, 0xed, 0xfe},
		[4]byte{0xca, 0xfe, 0xba, 0xbe},
		[4]byte{0xbe, 0xba, 0xfe, 0xca}:
		return true
	}
	return false
}

func TestExecutableMatchesHost(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	placeholder := write("mihomo-placeholder", []byte("mihomo-binary"))
	if ok, _ := executableMatchesPlatform(placeholder, "linux", "amd64"); ok {
		t.Fatal("placeholder text must be rejected")
	}
	short := write("short", []byte("MZ"))
	if ok, _ := executableMatchesPlatform(short, "windows", "amd64"); ok {
		t.Fatal("short header must be rejected")
	}
	peMagic := write("fake.exe", []byte{'M', 'Z', 0x90, 0x00})
	if ok, _ := executableMatchesPlatform(peMagic, "linux", "amd64"); ok {
		t.Fatal("PE binary must be rejected on linux")
	}
	elfMagic := write("fake-elf", []byte{0x7f, 'E', 'L', 'F', 2, 1, 1, 0})
	if ok, _ := executableMatchesPlatform(elfMagic, "windows", "amd64"); ok {
		t.Fatal("ELF binary must be rejected on windows")
	}
	machoMagic := write("fake-macho", []byte{0xcf, 0xfa, 0xed, 0xfe, 0, 0, 0, 0})
	if ok, _ := executableMatchesPlatform(machoMagic, "linux", "amd64"); ok {
		t.Fatal("Mach-O binary must be rejected on linux")
	}

	// 正向匹配：当前正在运行的测试可执行文件必须与当前平台匹配。
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	if ok, reason := testExecutableMatchesHost(exe); !ok {
		t.Fatalf("current test executable %q should match host %s/%s, got reason=%q", exe, runtime.GOOS, runtime.GOARCH, reason)
	}
	// 同 OS 错架构：必须拒绝。
	wrongArch := "arm64"
	if runtime.GOARCH == "arm64" {
		wrongArch = "amd64"
	}
	if ok, reason := executableMatchesPlatform(exe, runtime.GOOS, wrongArch); ok {
		t.Fatalf("current executable %q must be rejected for wrong arch %s/%s", exe, runtime.GOOS, wrongArch)
	} else if reason == "" {
		t.Fatalf("expected non-empty rejection reason for wrong arch %s/%s", runtime.GOOS, wrongArch)
	}
}
