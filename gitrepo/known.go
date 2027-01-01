package gitrepo

import (
	"os"
	"regexp"
	"slices"
	"strings"
)

// known are the settings of a repository that start nothing when git looks: what clone,
// branch and the like write there, and what people set for one repository. Each line is a
// section and what may be in it, * being any name; one that begins with a blank goes on.
//
// What is not here is asked about, also what is harmless and nobody thought of: that costs
// a question. Left out are all that have git start a program to look: core.fsmonitor with a
// name in it, diff.external, diff.*.command, diff.*.textconv, filter.*.clean, filter.*.process,
// hook.*, gpg.*, remote.*.uploadpack, the pagers, with what makes git use them
// (log.showSignature, pretty.*). Here are some that start one to do other things: git asks
// credential.helper for a password, and runs core.sshCommand, when it goes to a server, and
// Calm has it stay here; core.editor is for a message. The tests set each that git knows of to
// a program, and have git look in ten ways.
//
// Some are looked at elsewhere: core.hooksPath and core.worktree for where they lead, and so
// the files that git reads names, patterns or commits in (names); and include.path, because git
// has read what is included, and says so with the rest.
const known = `
core repositoryformatversion filemode bare logallrefupdates ignorecase precomposeunicode symlinks worktree hookspath
  autocrlf eol safecrlf whitespace quotepath abbrev commentchar commentstring editor sshcommand
  bigfilethreshold compression loosecompression checkstat trustctime untrackedcache preloadindex splitindex
  commitgraph multipackindex sparsecheckout sparsecheckoutcone sharedrepository excludesfile attributesfile protecthfs protectntfs longpaths fscache
extensions objectformat refstorage worktreeconfig relativeworktrees preciousobjects partialclone
include path
includeif.* path
remote *
remote.* url pushurl fetch push tagopt proxy mirror prune prunetags followremotehead skipdefaultupdate skipfetchall promisor partialclonefilter gh-resolved
branch *
branch.* *
submodule active recurse fetchjobs
submodule.* url active branch update ignore shallow fetchrecursesubmodules
user name email signingkey useconfigonly
author name email
committer name email
commit gpgsign template cleanup verbose status
tag gpgsign sort
gpg format
init defaultbranch
pull *
push *
fetch *
rebase *
rerere *
merge ff conflictstyle autostash stat log renames verbosity
advice *
color *
color.* *
column *
status branch short showuntrackedfiles showstash relativepaths renames aheadbehind
diff algorithm colormoved colormovedws context interhunkcontext indentheuristic mnemonicprefix noprefix renames renamelimit
  ignoresubmodules submodule statgraphwidth suppressblankempty wserrorhighlight autorefreshindex
diff.* binary wordregex xfuncname
log date decorate abbrevcommit follow
blame date showroot blankboundary ignorerevsfile
index version threads sparse
feature *
gc *
pack *
maintenance *
maintenance.* *
credential *
credential.* *
http *
http.* *
url.* insteadof pushinsteadof
lfs repositoryformatversion url fetchinclude fetchexclude concurrenttransfers
lfs.* access locksverify
gitflow *
gitflow.* *
gui *
i18n *
svn *
svn-remote.* *
`

// key is the name of a setting: section and name in small letters, which is how git takes
// them, and what is between as it is.
type key struct{ section, sub, name string }

// parse takes apart the name of a setting as git writes it: what is not between the two dots in
// lower case, however it stands in the file.
func parse(s string) key {
	section, rest, ok := strings.Cut(s, ".")
	if !ok {
		return key{section: s}
	}
	k := key{section: section, name: rest}
	if i := strings.LastIndexByte(rest, '.'); i >= 0 {
		k.sub, k.name = rest[:i], rest[i+1:]
	}
	return k
}

// family is where in known it would be.
func (k key) family() string {
	if k.sub != "" {
		return k.section + ".*"
	}
	return k.section
}

var families = func() map[string][]string {
	all, last := map[string][]string{}, ""
	for line := range strings.Lines(known) {
		words := strings.Fields(line)
		if len(words) == 0 {
			continue
		}
		if line[0] != ' ' {
			last, words = words[0], words[1:]
		}
		all[last] = append(all[last], words...)
	}
	return all
}()

// known says whether the setting starts nothing when git looks. has: it has a value at
// all; one that stands there without is true.
func (k key) known(value string, has bool) bool {
	switch k {
	case key{section: "core", name: "fsmonitor"}: // or else the name of a program. git's own, for true, is never started: Calm
		return !has || isBool.MatchString(value)
	case submodule: // the others have it go into what was a submodule once
		return value == "short"
	}
	names := families[k.family()]
	return slices.Contains(names, "*") || slices.Contains(names, k.name)
}

var isBool = regexp.MustCompile(`(?i)^(true|false|yes|no|on|off|[0-9]*)$`)

// isTrue says whether git takes value for true, or may: 1k is, and 0x1.
func isTrue(value string, has bool) bool { return !has || !isFalse.MatchString(value) }

var isFalse = regexp.MustCompile(`(?i)^(false|no|off|0*)$`)

// names says whether its value is a file that git reads, and may print a line of.
func (k key) names() bool {
	return k.sub == "" && slices.Contains([]string{"core excludesfile", "core attributesfile", "blame ignorerevsfile"}, k.section+" "+k.name)
}

// starts says whether its value is a program that git starts: for the user to read.
func (k key) starts() bool {
	switch k.family() + " " + k.name {
	case "core fsmonitor", "core pager", "core askpass", "diff external", "diff.* command", "diff.* textconv", "filter.* clean", "filter.* process", "filter.* smudge",
		"hook.* command", "gpg program", "gpg.* program", "remote.* uploadpack", "remote.* receivepack", "merge.* driver", "interactive difffilter":
		return true
	}
	return k.section == "pager"
}

// submodule is how git shows that a submodule is at another commit.
var submodule = key{section: "diff", name: "submodule"}

// Simple is Key without what somebody may have written into it: filter.….clean.
func (f Found) Simple() string {
	k := parse(f.Key)
	switch {
	case f.Key == Hook:
		return "the hook " + Hook
	case k == submodule:
		return f.Key
	case !k.starts():
		return "a setting that is not known"
	case k.sub != "" && !isPlain.MatchString(k.sub):
		return k.section + ".…." + k.name
	}
	return f.Key
}

var isPlain = regexp.MustCompile(`^[A-Za-z0-9_-]{1,20}$`)

// password says whether a setting is an address with a password in it: git remote -v would
// print it.
func password(name, value string) bool {
	k := parse(name)
	if k.section != "remote" && k.section != "url" {
		return false
	}
	return slices.ContainsFunc([]string{value, k.sub}, func(s string) bool {
		m := isAddress.FindStringSubmatch(s)
		return m != nil && (m[2] != "" || len(m[1]) >= shortestToken)
	})
}

// https://lin@… says who, and https://ghp_…@… is a token in the place of a name.
const shortestToken = 20

var isAddress = regexp.MustCompile(`^[A-Za-z0-9+.-]+://([^/:@]*)(:[^/]*)?@`)

// set is a setting as it stands in a file.
type set struct {
	key  key
	line int
}

var (
	isSection = regexp.MustCompile(`^[ \t]*\[[ \t]*([A-Za-z0-9.-]+)(?:[ \t]+"((?:[^"\\]|\\.)*)")?[ \t]*\](.*)$`)
	isSetting = regexp.MustCompile(`^[ \t]*([A-Za-z][A-Za-z0-9-]*)[ \t]*(?:=[ \t]*(.*?)[ \t]*)?$`)
	unescape  = regexp.MustCompile(`\\(.)`)
)

// scan finds what is set in a file of settings, and where: git does not tell the line. It
// is to show somebody the place. What git reads, git says.
func scan(b []byte) []set {
	var all []set
	var in key
	n, goesOn := 0, false
	for text := range strings.Lines(string(b)) {
		n++
		text = strings.TrimRight(text, "\r\n")
		was := goesOn
		goesOn = strings.HasSuffix(text, `\`)
		if was {
			continue
		}
		if m := isSection.FindStringSubmatch(text); m != nil {
			section, sub, _ := strings.Cut(strings.ToLower(m[1]), ".") // [branch.Main] is an old way to write [branch "main"]
			if m[2] != "" {
				sub = unescape.ReplaceAllString(m[2], "$1")
			}
			in, text = key{section: section, sub: sub}, m[3]
		}
		if m := isSetting.FindStringSubmatch(text); m != nil && in.section != "" {
			all = append(all, set{key{in.section, in.sub, strings.ToLower(m[1])}, n})
		}
	}
	return all
}

// line is where in file the nth of the settings called k stands; 0: it is not to be found.
func line(file string, k key, nth int) int {
	b, err := os.ReadFile(file)
	if err != nil {
		return 0
	}
	for _, s := range scan(b) {
		if s.key == k {
			if nth--; nth == 0 {
				return s.line
			}
		}
	}
	return 0
}
