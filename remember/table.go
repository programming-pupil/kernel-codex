package remember

// Default is for which commands the user may say yes from now on, and how much of the
// command that yes is about. Each line: the words up to the one that says what the command
// does, the options that may stand among them, what else may follow, and another command of
// the same program, which is none of this.
//
// A line is here if all four are so, whatever follows those words, for the rule that is kept
// says nothing of what follows:
//
//  1. it is still the same thing. git stash is not here: git stash drop is another;
//  2. nothing is lost that cannot be had back. rm is not here, nor cp, nor git restore;
//  3. nothing is sent anywhere. git push is not here, nor curl, nor npm publish;
//  4. it does not read out whatever file it is given. jq is not here, nor awk.
//
// What is not here, nobody has looked at, or it failed: it is asked about each time, as
// before. Who wants it all the same writes the rule, which is a line in a file (Lesson 115).
//
// Nearly all of them run what the project has in its files, which is marked with a *: a
// Makefile, tests, a script. They can do whatever that does. The name is agreed to, and not
// what stands behind it today.
//
// … is a word, whichever it is; …… are one or more, all of which are kept: make test ship is
// two things to do, and a yes to make test is none to it (Allowed). (a,b)…… are these and no
// others. <file> is a file of the project's, by its path from there.
//
// An option is written as in package readonly: -C= has a value, and -j[=] may have one, right
// behind it. The options of a line are kept as they stand, with their values, in front of the
// last word and behind it: git -C web commit is another rule than git commit, and make test -f
// ci.mk another than make test. Those that may follow and make no difference, go test -race, are
// in the lines with a +. An option that is in neither is asked about each time, for the same
// reason as a command: go test -exec runs a program, gradle --scan sends off what it did,
// pytest --basetemp empties a folder first, and gh --jq reads out $ENV. So is make test PY=sh, and
// what is no option's value, but an address, gh pr view https://…, which is of whatever project,
// or @args.txt, out of which pytest, mypy and tsc read more options.
//
// <args> is what goes to a program of the project's, and nobody here knows what it makes of
// that: python3 manage.py test is one thing, and python3 manage.py flush another; deploy.sh
// --dry-run is not deploy.sh. All of it is kept up to the last word that may be one of these.
// What is not, behind that, is the path of a file, or a number. -- <args>: that begins at the
// --; [--] <args>: or with the first word that is no option.
const Default = `
* make ……                            | -C= -f= --directory= --file= --makefile= -j[=] -k -s -B | -k | deploy
* just ……                            | -f= -d= --justfile= --working-directory=                | --verbose          | deploy
* rake ……                            | -f= --rakefile=                                         | --trace            | deploy
* gradle ……                          | -p= --project-dir= -q --offline                         | --info             | publish
* ./gradlew ……                       | -p= --project-dir= -q --offline                         | --info             | publish
* mvn (clean,validate,compile,test-compile,test,package,verify)……       | -f= --file= -q -B -o -ntp | -Dtest=CartTest | mvn deploy
* ./mvnw (clean,validate,compile,test-compile,test,package,verify)……    | -f= --file= -q -B -o -ntp | -Dtest=CartTest | ./mvnw deploy

* npm run … [--] <args>              | -w= --prefix= --workspace= --workspaces --silent -s     | --silent           | deploy
* npm test [--] <args>               | -w= --prefix= --workspace= --workspaces --silent -s     | --silent           | npm publish
* npm ci                             | --prefix=                                               | --ignore-scripts   | npm install left-pad
* pnpm run … <args>                  | -C= --dir= --filter= -F= -r --silent -s                 | src/cart.ts        | deploy
* pnpm test <args>                   | -C= --dir= --filter= -F= -r --silent -s                 | src/cart.ts        | pnpm publish
* yarn run … <args>                  | --cwd= --silent -s                                      | src/cart.ts        | deploy
* yarn test <args>                   | --cwd= --silent -s                                      | src/cart.ts        | yarn publish
* bun run … <args>                   | --cwd= --silent                                         | src/cart.ts        | deploy
* bun test                           | --cwd=                                                  | --watch            | bun publish
* npx tsc                            | -p= --project= -b --build                               | --noEmit           | npx left-pad
* npx eslint                         | -c= --config=                                           | --fix .            | npx left-pad
* npx prettier --write               |                                                         | .                  | npx prettier a.json
* npx prettier --check               |                                                         | .                  | npx prettier a.json
* npx jest                           |                                                         | --watch            | npx left-pad
* npx vitest                         |                                                         | --watch            | npx left-pad
* tsc                                | -p= --project= -b --build                               | --noEmit           |
* eslint                             | -c= --config=                                           | --fix .            |
* prettier --write                   |                                                         | .                  | prettier a.json
* prettier --check                   |                                                         | .                  | prettier a.json

* go test                            | -C=                                                     | -count=1 ./...     | go install
* go build                           | -C=                                                     | -o bin/app .       | go install
* go vet                             | -C=                                                     | ./...              | go install
* go run … <args>                    | -C= -race -tags=                                        | docs/note.txt      | go install
* go generate                        | -C=                                                     | ./...              | go install
* go mod tidy                        | -C=                                                     | -v                 | go mod edit
  go fmt                             | -C=                                                     | ./...              | go install
  gofmt                              |                                                         | -w .               |
* golangci-lint run                  | -c= --config=                                           | --fix              | golangci-lint cache clean
* cargo test -- <args>               | --manifest-path= --quiet -q --locked --offline          | --release          | cargo publish
* cargo build                        | --manifest-path= --quiet -q --locked --offline          | --release          | cargo publish
* cargo check                        | --manifest-path= --quiet -q --locked --offline          | --release          | cargo publish
* cargo clippy -- <args>             | --manifest-path= --quiet -q --locked --offline          | --fix              | cargo publish
* cargo run [--] <args>              | --manifest-path= --quiet -q --locked --offline -p= --package= --bin= --example= | --release | cargo publish
  cargo fmt -- <args>                | --manifest-path= --quiet -q                             | --all              | cargo publish

* python <file> <args>               | -u -B -I -O                                             | docs/note.txt      |
* python3 <file> <args>              | -u -B -I -O                                             | docs/note.txt      |
* node <file> <args>                 |                                                         | docs/note.txt      |
* ruby <file> <args>                 |                                                         | docs/note.txt      |
* bash <file> <args>                 |                                                         | docs/note.txt      |
* sh <file> <args>                   |                                                         | docs/note.txt      |
* <file> <args>                      |                                                         | docs/note.txt      |
* python -m pytest                   | -u -B -I -O                                             | -x                 | python -m pip install left-pad
* python3 -m pytest                  | -u -B -I -O                                             | -x                 | python3 -m pip install left-pad
* python -m unittest                 | -u -B -I -O                                             | -v                 | python -m pip install left-pad
* python3 -m unittest                | -u -B -I -O                                             | -v                 | python3 -m pip install left-pad
* python -m mypy                     |                                                         | .                  | python -m pip install left-pad
* python3 -m mypy                    |                                                         | .                  | python3 -m pip install left-pad
  python -m py_compile               |                                                         | a.py               | python -m pip install left-pad
  python3 -m py_compile              |                                                         | a.py               | python3 -m pip install left-pad
* pytest                             |                                                         | -x                 |
* mypy                               |                                                         | .                  |
* ruff check                         |                                                         | --fix              | ruff clean
  ruff format                        |                                                         | .                  | ruff clean
* bundle exec rspec                  |                                                         | --fail-fast        | bundle install

* swift test                         | --package-path=                                         | --parallel         | swift package reset
* swift build                        | --package-path=                                         | -c release         | swift package reset
* dotnet test                        |                                                         | --no-build         | dotnet nuget push a.nupkg
* dotnet build                       |                                                         | -c Release         | dotnet nuget push a.nupkg
* docker compose up                  | -f= -p= --profile=                                      | -d                 | docker compose down -v

* git commit                         | -C=                                                     | --amend            | git push
* git add                            | -C=                                                     | -A                 | git push
  gh pr view                         | -R= --repo=                                             | 12 --comments      | gh pr create
  gh pr list                         | -R= --repo=                                             | --state all        | gh pr create
  gh pr diff                         | -R= --repo=                                             | 12                 | gh pr create
  gh pr checks                       | -R= --repo=                                             | 12                 | gh pr create
  gh issue view                      | -R= --repo=                                             | 12 --comments      | gh issue create
  gh issue list                      | -R= --repo=                                             | --state all        | gh issue create
  docker ps                          |                                                         | -a                 | docker rm app
  docker logs                        |                                                         | -f app             | docker rm app
  docker compose ps                  | -f= -p= --profile=                                      | -a                 | docker compose down -v
  docker compose logs                | -f= -p= --profile=                                      | -f                 | docker compose down -v

  mkdir                              |                                                         | -p docs            | touch
  touch                              |                                                         | docs/note.txt      | rm a.txt

+ make                     | -j[=] --jobs[=] -k --keep-going -s --silent --quiet -B --always-make -w --print-directory --no-print-directory --trace --warn-undefined-variables
+ just                     | -v --verbose -q --quiet
+ rake                     | --trace -q --quiet -s --silent
+ gradle, ./gradlew        | -q --quiet -i --info -d --debug -s --stacktrace --offline --continue --parallel --no-daemon --build-cache --no-build-cache --rerun-tasks --console= --tests=
+ mvn, ./mvnw              | -q -B -o -e -ntp -nsu -ff -fae -am -pl= -T= -Dtest= -Dit.test= -DskipTests[=] -DskipITs[=] -DfailIfNoTests= -Dsurefire.failIfNoSpecifiedTests=

+ npm run, npm test        | --silent -s --if-present
+ npm ci                   | --ignore-scripts --no-audit --no-fund --silent -s --offline --prefer-offline --omit= --include=
+ bun test                 | --watch --bail[=] --coverage --only -t= --test-name-pattern= --timeout=
+ npx tsc, tsc             | --noEmit --watch -w --pretty --incremental --skipLibCheck --strict --listFiles
+ npx eslint, eslint       | --fix --quiet --cache --color --no-color --ext= --max-warnings= --no-error-on-unmatched-pattern
+ npx prettier, prettier   | --cache --ignore-unknown -u --log-level= --no-error-on-unmatched-pattern
+ npx jest                 | --watch --watchAll --ci --verbose --silent --coverage -i --runInBand --bail[=] -o --onlyChanged --passWithNoTests --no-cache --detectOpenHandles --forceExit -t= --testNamePattern= --testPathPattern= --maxWorkers=
+ npx vitest               | --run --watch -w --silent --coverage --bail= --changed --passWithNoTests --no-file-parallelism -t= --testNamePattern=

+ go test                  | -v -x -race -short -failfast -cover -benchmem -json -trimpath -fullpath -a -count= -run= -skip= -timeout= -parallel= -bench= -benchtime= -covermode= -coverpkg= -cpu= -shuffle= -list= -tags= -vet= -p=
+ go build                 | -v -x -race -trimpath -a -json -o= -p= -tags= -buildvcs=
+ go vet                   | -v -x -json -tags=
+ go generate              | -v -x -run= -skip= -tags=
+ go mod tidy              | -v -x
+ go fmt                   | -x
+ gofmt                    | -w -l -d -s -e
+ golangci-lint run        | --fix -v --verbose --fast --timeout= --build-tags= -E= --enable= -D= --disable= --enable-only= --new --new-from-rev= --max-same-issues= --max-issues-per-linter=
+ cargo test, cargo build, cargo check, cargo clippy, cargo run | -r --release -q --quiet -v --verbose --locked --offline --frozen --all-features --no-default-features -F= --features= -j= --jobs=
+ cargo test, cargo build, cargo check, cargo clippy | --all --workspace --lib --bins --tests --examples --benches --all-targets --keep-going -p= --package= --bin= --example= --test= --message-format=
+ cargo test               | --doc --no-run --no-fail-fast
+ cargo clippy             | --fix
+ cargo fmt                | --all --check -q --quiet -v --verbose

+ pytest, python -m pytest, python3 -m pytest | -x --exitfirst -v --verbose -q --quiet -s --capture= -l --showlocals -k= -m= -r= --lf --last-failed --ff --failed-first --nf --sw --stepwise --maxfail= --tb= --durations= --co --collect-only --no-header --no-summary --disable-warnings --strict-markers --color= --cov[=] --no-cov -n= --timeout= --ignore= --deselect=
+ python -m unittest, python3 -m unittest | -v --verbose -q --quiet -f --failfast -b --buffer --locals -k= -s= -p= -t=
+ mypy, python -m mypy, python3 -m mypy | --strict --pretty --ignore-missing-imports --show-error-codes --show-error-context --no-error-summary --no-incremental --check-untyped-defs -p= -m=
+ ruff check               | --fix --diff --statistics --show-fixes -q --quiet -w --watch --select= --ignore= --extend-select= --output-format=
+ ruff format              | --check --diff -q --quiet
+ bundle exec rspec        | --fail-fast[=] -b --backtrace --color --no-color --only-failures --next-failure --profile[=] -e= --example= -t= --tag= --order= --seed= -f= --format=

+ swift test               | --parallel -v --verbose -q --quiet --enable-code-coverage -c= --configuration= --filter= --skip=
+ swift build              | -v --verbose -q --quiet -c= --configuration= --product= --target=
+ dotnet test, dotnet build | --no-restore --nologo -c= --configuration= -f= --framework= -v= --verbosity=
+ dotnet test              | --no-build --filter= -t --list-tests
+ dotnet build             | --no-incremental
+ docker compose up        | -d --detach --build --no-build --no-deps --no-color --quiet-pull --wait --wait-timeout=

+ git commit               | -m= --message= -a --all --amend --no-edit -q --quiet -v --verbose -s --signoff --allow-empty --fixup= --squash=
+ git add                  | -A --all -u --update -v --verbose -N --intent-to-add
+ gh pr view, gh issue view | -c --comments --json=
+ gh pr list, gh issue list | -s= --state= -L= --limit= -A= --author= -a= --assignee= -l= --label= -S= --search= --json=
+ gh pr list               | -B= --base= -H= --head= -d --draft
+ gh pr diff               | --name-only --patch --color=
+ gh pr checks             | --required --watch --fail-fast -i= --interval= --json=
+ docker ps                | -a --all -q --quiet -l --latest -s --size --no-trunc -n= --last= -f= --filter= --format=
+ docker logs              | -f --follow -t --timestamps --details -n= --tail= --since= --until=
+ docker compose ps        | -a --all -q --quiet --services --orphans --status= --filter= --format=
+ docker compose logs      | -f --follow -t --timestamps --no-color --no-log-prefix -n= --tail= --since= --until=
+ mkdir                    | -p --parents -v --verbose
`
