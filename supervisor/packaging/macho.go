package packaging

import (
	"debug/macho"
	"fmt"
	"os"
	"sort"
)

func executableArchitectures(path string) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("packaging: open executable: %w", err)
	}
	defer file.Close()
	architectures := []string{}
	if thin, thinErr := macho.NewFile(file); thinErr == nil {
		defer thin.Close()
		name, ok := architectureName(thin.Cpu)
		if !ok {
			return nil, fmt.Errorf("packaging: unsupported Mach-O CPU")
		}
		architectures = append(architectures, name)
	} else {
		if _, err := file.Seek(0, 0); err != nil {
			return nil, err
		}
		fat, fatErr := macho.NewFatFile(file)
		if fatErr != nil {
			return nil, fmt.Errorf("packaging: invalid Mach-O executable")
		}
		defer fat.Close()
		for _, architecture := range fat.Arches {
			name, ok := architectureName(architecture.Cpu)
			if !ok {
				return nil, fmt.Errorf("packaging: unsupported universal CPU")
			}
			architectures = append(architectures, name)
		}
	}
	sort.Strings(architectures)
	if len(architectures) == 0 {
		return nil, fmt.Errorf("packaging: empty Mach-O executable")
	}
	return architectures, nil
}

func architectureName(cpu macho.Cpu) (string, bool) {
	switch cpu {
	case macho.CpuAmd64:
		return "amd64", true
	case macho.CpuArm64:
		return "arm64", true
	default:
		return "", false
	}
}
