package tracker

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

const engineFilename = "StellaSoraEngine.exe"

type LaunchSpec struct {
	Executable string
	Args       []string
	Env        []string // nil inherits the parent environment.
	WorkDir    string
	Source     string
	AssetsDir  string
}

type ResolveOptions struct {
	EnginePath string
	SourceDir  string
	ExeDir     string // Defaults to the running executable's directory.
	Cwd        string // Defaults to the current working directory.
	DataDir    string // Defaults to OutputDir, or ExeDir if both are empty.
	OutputDir  string // Defaults to DataDir.
	AppRoot    string // Defaults to ExeDir.
	AssetsDir  string // Overrides portrait asset discovery when the directory exists.
	Offline    bool
}

func ResolveEngine(opts ResolveOptions) (LaunchSpec, error) {
	cwd, exeDir, dataDir, err := resolveDirectories(opts)
	if err != nil {
		return LaunchSpec{}, err
	}
	outputDir := resolvePath(cwd, firstNonempty(opts.OutputDir, dataDir))
	appRoot := resolvePath(cwd, firstNonempty(opts.AppRoot, exeDir))
	projectRoots := append(searchRoots(cwd), searchRoots(exeDir)...)
	sources := trackerSourceDirs(cwd, opts.SourceDir, projectRoots)
	assetsDir := findAssetsDir(cwd, exeDir, dataDir, opts.AssetsDir, sources)

	args := []string{"--output", outputDir, "--app-root", appRoot}
	if assetsDir != "" {
		args = append(args, "--assets", assetsDir)
	}
	if opts.Offline {
		args = append(args, "--offline")
	}

	enginePaths := []string{
		resolvePath(cwd, opts.EnginePath),
		resolvePath(cwd, os.Getenv("SS_CAFE_TRACKER_ENGINE")),
	}
	for _, root := range []string{exeDir, dataDir, filepath.Join(cwd, "build")} {
		enginePaths = append(enginePaths,
			filepath.Join(root, "engine", engineFilename),
			filepath.Join(root, "engine", "StellaSoraEngine", engineFilename),
			filepath.Join(root, engineFilename),
		)
	}
	for _, candidate := range enginePaths {
		if regularFile(candidate) {
			return LaunchSpec{
				Executable: candidate,
				Args:       args,
				WorkDir:    filepath.Dir(candidate),
				Source:     "sidecar",
				AssetsDir:  assetsDir,
			}, nil
		}
	}

	var pythonErr error
	for _, source := range sources {
		if !regularFile(filepath.Join(source, "stellasora_toolkit", "desktop_engine.py")) {
			continue
		}
		pythonRoots := append(searchRoots(source), projectRoots...)
		python, err := findPython(pythonRoots)
		if err != nil {
			pythonErr = err
			continue
		}
		entryArgs := []string{"-m", "stellasora_toolkit.desktop_engine"}
		if wrapper := filepath.Join(source, "engine_entry.py"); regularFile(wrapper) {
			entryArgs = []string{wrapper}
		}
		env := append(os.Environ(), "PYTHONPATH="+source, "PYTHONUTF8=1", "PYTHONIOENCODING=utf-8")
		return LaunchSpec{
			Executable: python,
			Args:       append(entryArgs, args...),
			Env:        env,
			WorkDir:    source,
			Source:     "python-dev",
			AssetsDir:  assetsDir,
		}, nil
	}
	if pythonErr != nil {
		return LaunchSpec{}, fmt.Errorf("已找到招募档案引擎源码，但找不到 Python 运行环境: %w", pythonErr)
	}
	return LaunchSpec{}, fmt.Errorf("找不到招募档案引擎 %s 或开发源码，请检查 SS_CAFE_TRACKER_ENGINE 和 SS_CAFE_TRACKER_SOURCE", engineFilename)
}

// ResolveAssetsDir returns the first available portrait directory, or an empty string.
func ResolveAssetsDir(opts ResolveOptions) string {
	cwd, exeDir, dataDir, err := resolveDirectories(opts)
	if err != nil {
		return ""
	}
	projectRoots := append(searchRoots(cwd), searchRoots(exeDir)...)
	return findAssetsDir(cwd, exeDir, dataDir, opts.AssetsDir, trackerSourceDirs(cwd, opts.SourceDir, projectRoots))
}

func resolveDirectories(opts ResolveOptions) (cwd, exeDir, dataDir string, err error) {
	cwd, err = filepath.Abs(opts.Cwd)
	if err != nil {
		return "", "", "", fmt.Errorf("无法定位当前工作目录: %w", err)
	}
	exeDir = opts.ExeDir
	if exeDir == "" {
		executable, err := os.Executable()
		if err != nil {
			return "", "", "", fmt.Errorf("无法定位程序目录: %w", err)
		}
		exeDir = filepath.Dir(executable)
	}
	exeDir = resolvePath(cwd, exeDir)
	dataDir = resolvePath(cwd, firstNonempty(opts.DataDir, opts.OutputDir, exeDir))
	return cwd, exeDir, dataDir, nil
}

func trackerSourceDirs(cwd, sourceDir string, projectRoots []string) []string {
	var sources []string
	for _, root := range []string{sourceDir, os.Getenv("SS_CAFE_TRACKER_SOURCE")} {
		if root != "" {
			root = resolvePath(cwd, root)
			sources = append(sources, root, filepath.Join(root, "third_party", "stellasora-tracker"))
		}
	}
	for _, root := range projectRoots {
		if regularFile(filepath.Join(root, "stellasora_toolkit", "desktop_engine.py")) {
			sources = append(sources, root)
		}
		sources = append(sources, filepath.Join(root, "third_party", "stellasora-tracker"))
	}
	return sources
}

func findAssetsDir(cwd, exeDir, dataDir, override string, sources []string) string {
	candidates := []string{
		resolvePath(cwd, override),
		resolvePath(cwd, os.Getenv("SS_CAFE_TRACKER_ASSETS")),
		filepath.Join(exeDir, "engine", "assets"),
		filepath.Join(exeDir, "assets"),
		filepath.Join(dataDir, "engine", "assets"),
		filepath.Join(cwd, "build", "engine", "assets"),
	}
	for _, source := range sources {
		candidates = append(candidates, filepath.Join(source, "assets"))
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
	}
	return ""
}

func resolvePath(root, path string) string {
	if path == "" {
		return ""
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(root, path)
}

func firstNonempty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func searchRoots(dir string) []string {
	roots := []string{dir}
	for range 3 {
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		roots = append(roots, parent)
		dir = parent
	}
	return roots
}

func findPython(roots []string) (string, error) {
	for _, root := range roots {
		candidate := filepath.Join(root, ".venv-tracker", "Scripts", "python.exe")
		if regularFile(candidate) {
			return candidate, nil
		}
	}
	python, err := exec.LookPath("python")
	if err != nil {
		return "", err
	}
	return filepath.Abs(python)
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
