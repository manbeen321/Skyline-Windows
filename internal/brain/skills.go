package brain

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"skyline-windows/internal/core"
	"skyline-windows/internal/skillsdata"
)

// SkillShelf loads both embedded built-in Skyline skills and user custom .md skills.
type SkillShelf struct {
	UserDir string
}

func NewSkillShelf(userDir string) *SkillShelf {
	return &SkillShelf{UserDir: userDir}
}

func (s *SkillShelf) All() []core.Skill {
	byName := make(map[string]core.Skill)

	// 1. Embedded built-in skills
	_ = fs.WalkDir(skillsdata.BuiltIn, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(strings.ToLower(path), ".md") {
			return nil
		}
		raw, err := skillsdata.BuiltIn.ReadFile(path)
		if err != nil {
			return nil
		}
		sk := parseSkillMarkdown(strings.TrimSuffix(filepath.Base(path), ".md"), string(raw), true, "")
		byName[strings.ToLower(sk.Name)] = sk
		return nil
	})

	// 2. User skills override or extend built-ins
	if s.UserDir != "" {
		entries, err := os.ReadDir(s.UserDir)
		if err == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
					continue
				}
				full := filepath.Join(s.UserDir, e.Name())
				raw, err := os.ReadFile(full)
				if err != nil {
					continue
				}
				sk := parseSkillMarkdown(strings.TrimSuffix(e.Name(), ".md"), string(raw), false, full)
				byName[strings.ToLower(sk.Name)] = sk
			}
		}
	}

	out := make([]core.Skill, 0, len(byName))
	for _, sk := range byName {
		out = append(out, sk)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Match selects relevant skills for a request & current app, plus returns remaining shelf items.
func (s *SkillShelf) Match(request string, state core.ScreenState) (active []core.Skill, shelf []core.Skill) {
	all := s.All()
	reqLower := strings.ToLower(request)
	appLower := strings.ToLower(state.AppName)
	addrLower := strings.ToLower(state.Address)

	for _, sk := range all {
		matched := false
		for _, a := range sk.Apps {
			if a != "" && strings.EqualFold(a, appLower) {
				matched = true
				break
			}
		}
		if !matched {
			for _, site := range sk.Sites {
				if site != "" && strings.Contains(addrLower, strings.ToLower(site)) {
					matched = true
					break
				}
			}
		}
		if !matched && sk.WordsRegex != "" {
			if re, err := regexp.Compile("(?i)" + sk.WordsRegex); err == nil && re.MatchString(reqLower) {
				matched = true
			}
		}
		if matched && len(active) < 3 {
			active = append(active, sk)
		} else {
			shelf = append(shelf, sk)
		}
	}
	return active, shelf
}

func parseSkillMarkdown(fallbackName, raw string, builtIn bool, path string) core.Skill {
	sk := core.Skill{
		Name:     fallbackName,
		BuiltIn:  builtIn,
		FilePath: path,
	}
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "---") {
		rest := trimmed[3:]
		if idx := strings.Index(rest, "\n---"); idx >= 0 {
			header := rest[:idx]
			sk.Text = strings.TrimSpace(rest[idx+4:])
			for _, line := range strings.Split(header, "\n") {
				line = strings.TrimSpace(line)
				k, v, ok := strings.Cut(line, ":")
				if !ok {
					continue
				}
				k = strings.ToLower(strings.TrimSpace(k))
				v = strings.TrimSpace(v)
				switch k {
				case "name":
					if v != "" {
						sk.Name = v
					}
				case "description":
					sk.Description = v
				case "apps":
					sk.Apps = splitCSV(v)
				case "sites":
					sk.Sites = splitCSV(v)
				case "words":
					sk.WordsRegex = v
				}
			}
			return sk
		}
	}
	sk.Text = trimmed
	if sk.Description == "" {
		firstLine := strings.SplitN(trimmed, "\n", 2)[0]
		sk.Description = cleanOneLine(firstLine, 120)
	}
	return sk
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
