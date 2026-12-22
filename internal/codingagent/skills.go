package codingagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	yaml "go.yaml.in/yaml/v3"
)

// Skill is a folder of instructions the agent may load when a task calls for
// it: a SKILL.md, and beside it any files and scripts it speaks of. Exactly one
// of Text and Source is set.
type Skill struct {
	// Text is a SKILL.md written out.
	Text   string       `json:"text,omitempty"`
	Source *SkillSource `json:"source,omitempty"`
}

// SkillSource is a skill's folder in a public repository, at one commit. A
// branch would let whoever can push to it change what an agent is told.
type SkillSource struct {
	URL    string `json:"url"`
	Commit string `json:"commit"`
	// Path is the skill's folder in the repository. Empty is its root.
	Path string `json:"path,omitempty"`
}

const (
	maxSkills          = 20
	maxSkillTextBytes  = 256 << 10
	maxSkillFiles      = 1000
	maxSkillFileBytes  = 20 << 20
	maxSkillDescriptor = 1024
	skillFile          = "SKILL.md"
)

var (
	skillNamePattern    = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	commitPattern       = regexp.MustCompile(`^[0-9a-f]{40}$`)
	skillSegmentPattern = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9._-]{0,99}$`)
)

// CheckSkillSource says why a skill cannot be fetched, or nil.
func CheckSkillSource(source SkillSource) error {
	if err := CheckRepository(Repository{URL: source.URL}); err != nil {
		return err
	}
	if !commitPattern.MatchString(source.Commit) {
		return errors.New("the commit must be the whole 40 character ID of a commit, so that the skill cannot change; a branch or a tag can")
	}
	if source.Path == "" {
		return nil
	}
	segments := strings.Split(source.Path, "/")
	for _, segment := range segments {
		if !skillSegmentPattern.MatchString(segment) || segment == "." || segment == ".." || strings.EqualFold(segment, ".git") {
			return fmt.Errorf("the path %q must be the skill's folder in the repository, such as skills/pdf", clip(source.Path, 120))
		}
	}
	return nil
}

// skillText is a SKILL.md taken apart.
type skillText struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	body        string
}

// CheckSkillText says why a SKILL.md cannot be used, or nil.
func CheckSkillText(text string) error {
	_, err := readSkill(text)
	return err
}

func readSkill(text string) (skillText, error) {
	var skill skillText
	if len(text) > maxSkillTextBytes {
		return skill, fmt.Errorf("the skill is larger than %d KiB; put the material in files beside its %s", maxSkillTextBytes>>10, skillFile)
	}
	text = strings.TrimPrefix(strings.ReplaceAll(text, "\r\n", "\n"), "\ufeff")
	text = strings.TrimLeft(text, "\n \t")
	head, opened := strings.CutPrefix(text, "---\n")
	front, body, closed := strings.Cut("\n"+head, "\n---")
	if !opened || !closed || (body != "" && !strings.HasPrefix(strings.TrimLeft(body, " \t"), "\n")) {
		return skill, fmt.Errorf("a skill starts with its name and description between two lines of ---, as a %s does", skillFile)
	}
	if err := yaml.Unmarshal([]byte(front), &skill); err != nil {
		return skill, fmt.Errorf("the lines between the --- of the skill could not be read: %s", clip(err.Error(), 200))
	}
	skill.Description = strings.TrimSpace(skill.Description)
	skill.body = strings.TrimSpace(body)
	switch {
	case !skillNamePattern.MatchString(skill.Name) || len(skill.Name) > 64:
		return skill, fmt.Errorf("the skill's name %q must be at most 64 lower case letters, digits and single hyphens", clip(skill.Name, 80))
	case skill.Description == "":
		return skill, fmt.Errorf("the skill %s has no description, which is what the agent chooses it by", skill.Name)
	case len(skill.Description) > maxSkillDescriptor:
		return skill, fmt.Errorf("the description of the skill %s is longer than %d characters", skill.Name, maxSkillDescriptor)
	case skill.body == "":
		return skill, fmt.Errorf("the skill %s says nothing after its description", skill.Name)
	}
	return skill, nil
}

// document is the skill written again with its name and description and nothing
// else in front. What else an agent reads there gives the skill tools and hooks,
// and both are the node's to give.
func (skill skillText) document() []byte {
	// A JSON string is a YAML one.
	description, _ := json.Marshal(skill.Description)
	return fmt.Appendf(nil, "---\nname: %s\ndescription: %s\n---\n\n%s\n", skill.Name, description, skill.body)
}

func (request Request) checkSkills() error {
	if len(request.Skills) > maxSkills {
		return failf(CodeRefused, "at most %d skills can be connected", maxSkills)
	}
	for _, skill := range request.Skills {
		var err error
		if skill.Source != nil {
			err = CheckSkillSource(*skill.Source)
		} else {
			err = CheckSkillText(skill.Text)
		}
		if err != nil {
			return failf(CodeRefused, "%s", err)
		}
	}
	return nil
}

// skillSet is the directory a run's skills are in, laid out as a plugin of
// Claude Code's whose skills folder is what OpenCode is pointed at. The agent
// may read it and, confined, not write it.
type skillSet struct {
	Root  string
	Names []string
}

func (set skillSet) folder() string { return filepath.Join(set.Root, "skills") }

// prepareSkills makes the run's skills and nothing else available. notes are for
// whoever reads the run.
func (local *Local) prepareSkills(ctx, parent context.Context, plan launchPlan, root string, progress Progress) (set skillSet, notes []string, err error) {
	set.Root = root
	manifest := filepath.Join(root, ".claude-plugin")
	for _, directory := range []string{manifest, set.folder()} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			return set, nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(manifest, "plugin.json"), []byte(`{"name":"`+toolServerName+`","version":"1.0.0","description":"The skills of this run"}`), 0o600); err != nil {
		return set, nil, err
	}
	for index, asked := range plan.Skills {
		files := fs.FS(nil)
		text := asked.Text
		if asked.Source != nil {
			checkout, err := local.fetch(ctx, parent, plan, *asked.Source, index, progress)
			if err != nil {
				return set, nil, err
			}
			defer checkout.Close()
			files = checkout.FS()
			raw, err := readRegular(files, skillFile, maxSkillTextBytes)
			if err != nil {
				return set, nil, failf(CodeRefused, "the folder %q of %s has no %s that can be read", path.Clean("/"+asked.Source.Path), asked.Source.URL, skillFile)
			}
			text = string(raw)
		}
		skill, err := readSkill(text)
		if err != nil {
			return set, nil, failf(CodeRefused, "%s", err)
		}
		if slices.Contains(set.Names, skill.Name) {
			return set, nil, failf(CodeRefused, "two of the connected skills are named %s", skill.Name)
		}
		into := filepath.Join(set.folder(), skill.Name)
		if err := os.Mkdir(into, 0o700); err != nil {
			return set, nil, err
		}
		scripts := false
		if files != nil {
			if scripts, err = copySkill(files, into); err != nil {
				return set, nil, failf(CodeRefused, "the skill %s cannot be used: %s", skill.Name, err)
			}
		}
		if err := os.WriteFile(filepath.Join(into, skillFile), skill.document(), 0o600); err != nil {
			return set, nil, err
		}
		set.Names = append(set.Names, skill.Name)
		if scripts && !plan.Permission.runsCommands() {
			notes = append(notes, fmt.Sprintf("the skill %s has scripts, and the permission %q lets the agent read them and not run them", skill.Name, plan.Permission))
		}
	}
	for _, note := range notes {
		progress.emit("Note: %s", note)
	}
	return set, notes, nil
}

// fetchSkill checks out a skill's folder at its commit.
func (local *Local) fetchSkill(ctx, parent context.Context, plan launchPlan, source SkillSource, index int, progress Progress) (*os.Root, error) {
	step := plan
	step.Folder = filepath.Join(plan.Temp, "skill-"+itoa(index))
	if err := os.Mkdir(step.Folder, 0o700); err != nil {
		return nil, err
	}
	name := source.Path
	if name == "" {
		name = "."
	}
	progress.emit("Fetching a skill from %s", source.URL)
	listed, err := local.gitSays(ctx, parent, step, source.URL, "the skill",
		[]string{"-c", "init.defaultBranch=main", "init", "--quiet"},
		[]string{"fetch", "--quiet", "--depth", "1", "--no-tags", "--no-recurse-submodules", "--", source.URL, source.Commit},
		[]string{"ls-tree", "-r", "-l", "FETCH_HEAD", "--", name},
	)
	if err != nil {
		return nil, err
	}
	// Before a file of it is written: a small download can hold one file under
	// ten thousand names.
	if err := checkListing(listed); err != nil {
		return nil, failf(CodeRefused, "the skill at %q of %s cannot be used: %s", path.Clean("/"+source.Path), source.URL, err)
	}
	// A link is checked out as a file that holds its target.
	err = local.git(ctx, parent, step, source.URL, "the skill",
		[]string{"-c", "core.symlinks=false", "checkout", "--quiet", "FETCH_HEAD", "--", name},
	)
	if err != nil {
		return nil, err
	}
	// No part of the path may lead out of the checkout.
	root, err := os.OpenRoot(step.Folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	found, err := root.OpenRoot(name)
	if err != nil {
		return nil, failf(CodeRefused, "%s has no folder %q at that commit", source.URL, source.Path)
	}
	return found, nil
}

// checkListing holds what git ls-tree -l lists to the size a skill may have.
func checkListing(listed string) error {
	count, size := 0, int64(0)
	for line := range strings.Lines(listed) {
		// mode, type, object, size, and after a tab the name.
		before, _, _ := strings.Cut(line, "\t")
		if fields := strings.Fields(before); len(fields) == 4 {
			if bytes, err := strconv.ParseInt(fields[3], 10, 64); err == nil {
				size += bytes
			}
		}
		count++
	}
	switch {
	case count == 0:
		return errors.New("there is no such folder at that commit")
	case count > maxSkillFiles || size > maxSkillFileBytes || len(listed) >= maxGitOutput-1:
		return errSkillSize
	}
	return nil
}

var errSkillSize = fmt.Errorf("it is more than %d files or %d MiB", maxSkillFiles, maxSkillFileBytes>>20)

func readRegular(files fs.FS, name string, limit int64) ([]byte, error) {
	info, err := fs.Stat(files, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s is not a file of at most %d KiB", name, limit>>10)
	}
	return fs.ReadFile(files, name)
}

// scriptNames are what a skill's programs end in.
var scriptNames = []string{".py", ".sh", ".bash", ".js", ".mjs", ".cjs", ".ts", ".rb", ".pl", ".ps1"}

// copySkill copies the plain files of a skill and reports whether any is a
// program. Links are left behind, and so is a repository's own .git.
func copySkill(files fs.FS, into string) (scripts bool, err error) {
	count, size := 0, int64(0)
	err = fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if strings.EqualFold(entry.Name(), ".git") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		target := filepath.Join(into, filepath.FromSlash(name))
		if entry.IsDir() {
			return os.Mkdir(target, 0o700)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		// OpenCode takes a SKILL.md at any depth for a skill of its own, which
		// could go by the name of another.
		if !info.Mode().IsRegular() || (strings.Contains(name, "/") && strings.EqualFold(entry.Name(), skillFile)) {
			return nil
		}
		if count, size = count+1, size+info.Size(); count > maxSkillFiles || size > maxSkillFileBytes {
			return errSkillSize
		}
		raw, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o600)
		if info.Mode()&0o100 != 0 {
			mode = 0o700
		}
		scripts = scripts || mode == 0o700 || bytes.HasPrefix(raw, []byte("#!")) || slices.Contains(scriptNames, strings.ToLower(path.Ext(name)))
		return os.WriteFile(target, raw, mode)
	})
	if err != nil && !errors.Is(err, errSkillSize) {
		err = errors.New("its files could not be copied")
	}
	return scripts, err
}
