package readonly

// Default is the list. Each line is a program, the options kcodex knows of it,
// what else may follow, and, if the first of that is left out with some of the
// options, those.
//
// Not on it: what runs other programs (env, xargs, awk, and git, whose
// configuration names some: Lesson 112), what writes somewhere (tee; sort with -o), and what
// prints that nobody should send anywhere (env, ps with e). An option is left out
// if it does one of these, if it means one thing on macOS and another on Linux, or
// if nobody looked it up: a command that has it is asked about.
//
// Options: -x takes nothing; -x= has a value, which is N a number, text anything,
// glob a pattern for names, name a file of which no more than that is told, or lines
// what has sed print lines; --x[=] may have one, right behind it; -# is -5. A program
// may begin with what has to come first, command -v; of what the line for it without
// says, it has nothing. With * it has no options, and takes everything as it is; with +
// what follows the first thing that is no option is none either.
//
// Behind -- there are no options more, with all programs here but those whose options are
// whole words behind one -: for find it ends only the few that stand before the paths, and
// find -- . -delete deletes. So with one of those, -- is asked about. echo prints it.
//
// rg does what the last of the options says that say what it is to do: behind --files, -l,
// -c and --json have it search again, and with --hidden it reads what begins with a dot. The line for
// rg --files has those that only say which names to show, or how.
//
// What follows: file is read, and is no directory; tree is read with all there is
// below; of a name no more is told than ls does; format is what printf takes; date
// is +%Y. … is any number of those, or none. Less may follow than is written here.
const Default = `
pwd        | -L -P |
ls         | -1 -A -C -F -G -H -R -S -a -c -d -g -h -i -k -l -m -n -o -p -q -r -s -t -u -x --color[=] | name…
stat       | -L -x -c=text | name…
file       | -b -i -I -h --brief --mime --mime-type | name…
df         | -P -h -i -k | name…
du         | -a -c -h -k -m -s -x -d=N --max-depth=N | name…
find       | -a -and -o -or -not -empty -ls -print -print0 -prune -name=text -iname=text -path=text -ipath=text
           | -type=text -size=text -maxdepth=N -mindepth=N -mtime=N -mmin=N -newer=name -printf=text -xdev | name…
basename   | -a -s=text | text…
dirname    | | text…
realpath   | | name…
readlink   | -f -n | name…
which      | -a | text…
type       | -a | text…
command -v | | text…
rg --files | --hidden --no-ignore -g=text --glob=text --iglob=text -t=text -T=text --type=text --type-not=text --max-depth=N
           | --sort=text --sortr=text --null --no-messages --no-config -i -S -n -M=N --ignore-case --smart-case
           | --line-number --max-columns=N --color=text --column --heading --no-heading | name…

cat        | -A -E -T -b -e -n -s -t -v | file…
head       | -q -v -# -n=N -c=N --lines=N --bytes=N | file…
tail       | -q -v -r -# -n=N -c=N --lines=N --bytes=N | file…
nl         | -p -b=text -d=text -f=text -h=text -i=N -l=N -n=text -s=text -v=N -w=N | file…
wc         | -L -c -l -m -w --bytes --chars --lines --words | file…
sed        | -n -E -e=lines | lines file… | -e
cut        | -n -s -b=text -c=text -d=text -f=text | file…
sort       | -C -M -V -b -c -d -f -g -h -i -m -n -r -s -u -k=text -t=text | file…
uniq       | -c -d -i -u -f=N -s=N | file
tr         | -C -c -d -s | text text
paste      | -s -d=text | file…
comm       | -1 -2 -3 | file file
diff       | -B -N -a -b -i -q -u -w -U=N --brief --unified[=] | file file
cmp        | -l -s | file file

grep       | -A=N -B=N -C=N -E -F -G -H -L -c -e=text -h -i -l -m=N -n -o -q -s -v -w -x --color[=] | text file… | -e
rg         | -A=N -B=N -C=N -F -H -I -M=N -N -P -S -T=text -U -a -b -c -e=text -g=glob -h -i -j=N -l -m=N -n -o -p -q -r=text
           | -s -t=text -v -w -x --after-context=N --before-context=N --color=text --column --context=N --count --count-matches
           | --files-with-matches --files-without-match --fixed-strings --glob=glob --heading --iglob=glob --ignore-case
           | --json --line-number --max-columns=N --max-count=N --max-depth=N --multiline --no-config --no-filename --no-heading
           | --no-line-number --no-messages --null --only-matching --pcre2 --quiet --regexp=text --smart-case --sort=text
           | --sortr=text --stats --trim --type=text --type-list --type-not=text --vimgrep --with-filename --word-regexp
           | | text tree… | -e --regexp --type-list

echo       | * | text…
printf     | + | format text…
true       | |
false      | |
sleep      | | N
date       | -u -R | date
uname      | -a -m -p -r -s -v |
`
