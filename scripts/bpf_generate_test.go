// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestBPFGenerateMissingOutputs(t *testing.T) {
	for _, tc := range []struct {
		name     string
		targets  string
		stems    []string
		missing  []string
		generate bool
	}{
		{"new-package", "amd64,arm64", []string{"Bpf"}, []string{"bpf_x86_bpfel.go", "bpf_x86_bpfel.o", "bpf_arm64_bpfel.go", "bpf_arm64_bpfel.o"}, true},
		{"missing-architecture", "amd64,arm64", []string{"Bpf"}, []string{"bpf_arm64_bpfel.go", "bpf_arm64_bpfel.o"}, true},
		{"missing-binding", "amd64,arm64", []string{"Bpf"}, []string{"bpf_arm64_bpfel.go"}, true},
		{"missing-object", "amd64,arm64", []string{"Bpf"}, []string{"bpf_arm64_bpfel.o"}, true},
		{"new-directive", "amd64,arm64", []string{"Bpf", "NetSk", "BpfIter"}, []string{"bpfiter_x86_bpfel.go", "bpfiter_x86_bpfel.o", "bpfiter_arm64_bpfel.go", "bpfiter_arm64_bpfel.o"}, true},
		{"selected-architecture", "amd64", []string{"Bpf"}, []string{"bpf_x86_bpfel.go", "bpf_x86_bpfel.o"}, true},
		{"unselected-architecture", "amd64", []string{"Bpf"}, []string{"bpf_arm64_bpfel.go", "bpf_arm64_bpfel.o"}, false},
		{"up-to-date", "amd64,arm64", []string{"Bpf"}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := bpfGenerateFixture(t)
			bpfGeneratePackage(t, root, "existing", []string{"Bpf"}, nil)
			bpfGeneratePackage(t, root, "new", tc.stems, tc.missing)
			runBPFGenerate(t, root, tc.targets)

			log, err := os.ReadFile(filepath.Join(root, "generate.log"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			var expected []string
			if tc.generate {
				for _, target := range strings.Split(tc.targets, ",") {
					expected = append(expected, target+" ./pkg/new/")
				}
			}
			lines := strings.FieldsFunc(string(log), func(r rune) bool { return r == '\n' })
			if len(lines) != len(expected) {
				t.Fatalf("生成次数不符：期望 %v，实际 %v", expected, lines)
			}
			for _, line := range expected {
				if !strings.Contains(string(log), line+"\n") {
					t.Fatalf("未生成 %s：%s", line, log)
				}
			}
			for _, stem := range tc.stems {
				for _, target := range strings.Split(tc.targets, ",") {
					arch := target
					if target == "amd64" {
						arch = "x86"
					}
					for _, ext := range []string{"go", "o"} {
						path := filepath.Join(root, "pkg/new", strings.ToLower(stem)+"_"+arch+"_bpfel."+ext)
						if _, err := os.Stat(path); err != nil {
							t.Fatalf("产物缺失 %s：%v", path, err)
						}
					}
				}
			}
			runBPFGenerate(t, root, tc.targets)
			after, _ := os.ReadFile(filepath.Join(root, "generate.log"))
			if string(after) != string(log) {
				t.Fatalf("第二次执行不应重新生成：%s", after)
			}
		})
	}
}

func TestBPFGenerateDependencyUpdates(t *testing.T) {
	root := bpfGenerateFixture(t)
	bpfGeneratePackage(t, root, "existing", []string{"Bpf"}, nil)
	bpfGeneratePackage(t, root, "new", []string{"Bpf"}, nil)
	files, err := filepath.Glob(filepath.Join(root, "pkg/new/*_bpfel.*"))
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	for _, file := range files {
		if err := os.Chtimes(file, old, old); err != nil {
			t.Fatal(err)
		}
	}
	runBPFGenerate(t, root, "amd64,arm64")
	log, err := os.ReadFile(filepath.Join(root, "generate.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(log), "\n") != 2 || strings.Contains(string(log), "existing") {
		t.Fatalf("应只重新生成依赖变更的包：%s", log)
	}
	runBPFGenerate(t, root, "amd64,arm64")
	after, err := os.ReadFile(filepath.Join(root, "generate.log"))
	if err != nil || string(after) != string(log) {
		t.Fatalf("依赖已更新，不应重复生成：%s，%v", after, err)
	}
}

func bpfGenerateFixture(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("需要 GNU make")
	}
	root := t.TempDir()
	makefile, err := os.ReadFile("../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	writeBPFGenerateFile(t, filepath.Join(root, "Makefile"), string(makefile), 0o644)
	writeBPFGenerateFile(t, filepath.Join(root, "dependencies.Dockerfile"), "", 0o644)
	writeBPFGenerateFile(t, filepath.Join(root, "bpf2go"), "", 0o755)
	// stub 只模拟产物，不需要 Go 或 clang 工具链。
	writeBPFGenerateFile(t, filepath.Join(root, "bin/go"), `#!/bin/sh
set -eu
[ "$1" = generate ]
pkg=$4
printf '%s %s\n' "$BPF_TARGETS" "$pkg" >> generate.log
case "$BPF_TARGETS" in
    amd64) arch=x86 ;;
    arm64) arch=arm64 ;;
    *) exit 1 ;;
esac
for stem in $(awk '/^\/\/go:generate/ { for (i = 3; i <= NF; i++) if ($i == "source.c") print tolower($(i - 1)) }' "$pkg"/*.go); do
    printf 'package fixture\n' > "${pkg}${stem}_${arch}_bpfel.go"
    : > "${pkg}${stem}_${arch}_bpfel.o"
done
`, 0o755)
	return root
}

func bpfGeneratePackage(t *testing.T, root, pkg string, stems, missing []string) {
	t.Helper()
	var source strings.Builder
	source.WriteString("package fixture\n")
	for _, stem := range stems {
		source.WriteString("//go:generate $BPF2GO -cc $BPF_CLANG -cflags $BPF_CFLAGS -type event_t -target $BPF_TARGETS " + stem + " source.c -- -I.\n")
	}
	path := filepath.Join(root, "pkg", pkg, "source.go")
	writeBPFGenerateFile(t, path, source.String(), 0o644)
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	for _, stem := range stems {
		for _, arch := range []string{"x86", "arm64"} {
			base := strings.ToLower(stem) + "_" + arch + "_bpfel"
			deps := "pkg/" + pkg + "/" + base + ".go pkg/" + pkg + "/" + base + ".o: pkg/" + pkg + "/source.go\n"
			if !slices.Contains(missing, base+".go") || !slices.Contains(missing, base+".o") {
				writeBPFGenerateFile(t, filepath.Join(root, "pkg", pkg, base+".go.d"), deps, 0o644)
			}
			for _, ext := range []string{"go", "o"} {
				name := base + "." + ext
				if slices.Contains(missing, name) {
					continue
				}
				writeBPFGenerateFile(t, filepath.Join(root, "pkg", pkg, name), "", 0o644)
			}
		}
	}
}

func runBPFGenerate(t *testing.T, root, targets string) {
	t.Helper()
	cmd := exec.Command("make", "--no-print-directory", "generate", "BPF_TARGETS="+targets, "BPF2GO="+filepath.Join(root, "bpf2go"), "GOARCH=amd64")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(root, "bin")+":"+os.Getenv("PATH"))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("make generate 失败：%v\n%s", err, output)
	}
}

func writeBPFGenerateFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}
