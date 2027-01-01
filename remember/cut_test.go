package remember

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/shellsplit"
)

// TestCut: what is kept of a command. Each line of Default is in here.
func TestCut(t *testing.T) {
	used := map[*row]bool{}
	for line := range strings.Lines(strings.TrimSpace(`
make test                                     => make test
make test | tail -n 5                         => make test
make -C web -j4 test lint                     => make -C web -j4 test lint
make -j 4 test                                => make -j 4 test
make test -k                                  => make test
make --file=ci.mk test                        => make --file=ci.mk test
just check                                    => just check
npm run test:unit -- --watch                  => npm run test:unit -- --watch
npm run test:unit src/cart.test.js            => npm run test:unit
npm --prefix web run build                    => npm --prefix web run build
npm --prefix=web test                         => npm --prefix=web test
npm ci --ignore-scripts                       => npm ci
pnpm -C web run lint                          => pnpm -C web run lint
pnpm -Cweb test                               => pnpm -Cweb test
yarn run lint                                 => yarn run lint
yarn test a.js                                => yarn test
bun run dev                                   => bun run dev
bun test                                      => bun test
npx tsc --noEmit                              => npx tsc
npx tsc -p web                                => npx tsc -p web
npx eslint src                                => npx eslint
npx prettier --check .                        => npx prettier --check
npx prettier --write src                      => npx prettier --write
prettier --check .                            => prettier --check
npx jest                                      => npx jest
npx vitest run                                => npx vitest
tsc                                           => tsc
eslint .                                      => eslint
prettier --write a.js                         => prettier --write
go test ./... -run X                          => go test
go -C web test ./...                          => go -C web test
go build -o bin/shop .                        => go build
go vet ./...                                  => go vet
go run ./cmd/shop data/a.csv                  => go run ./cmd/shop
go run ./cmd/shop -port 8080 data/a.csv       => go run ./cmd/shop -port 8080
go generate ./...                             => go generate
go mod tidy                                   => go mod tidy
go fmt ./...                                  => go fmt
gofmt -l .                                    => gofmt
golangci-lint run ./...                       => golangci-lint run
cargo -q test                                 => cargo -q test
cargo build --release                         => cargo build
cargo check                                   => cargo check
cargo clippy                                  => cargo clippy
cargo run -- 8080                             => cargo run
cargo fmt                                     => cargo fmt
python tools/match.py 12                      => python tools/match.py
python3 -u monthly.py 2026-11                 => python3 -u monthly.py
python3 monthly.py --month 2026-11            => python3 monthly.py --month 2026-11
python3 manage.py test shop api/tests         => python3 manage.py test shop
python -m pytest -q                           => python -m pytest
python3 -m pytest api                         => python3 -m pytest
.venv/bin/python -m pytest api                => .venv/bin/python -m pytest
python -m unittest -v                         => python -m unittest
python3 -m unittest discover                  => python3 -m unittest
python -m mypy .                              => python -m mypy
python3 -m mypy .                             => python3 -m mypy
python -m py_compile a.py                     => python -m py_compile
python3 -m py_compile a.py                    => python3 -m py_compile
pytest -q api                                 => pytest
mypy .                                        => mypy
ruff check .                                  => ruff check
ruff format .                                 => ruff format
node tools/price.js 88                        => node tools/price.js
ruby tools/price.rb                           => ruby tools/price.rb
bash tools/check.sh api/                      => bash tools/check.sh
bash tools/check.sh --env=test api/           => bash tools/check.sh --env=test
bash tools/check.sh --env test api/           => bash tools/check.sh --env test
sh check.sh                                   => sh check.sh
bundle exec rspec spec                        => bundle exec rspec
rake -f ci.rake test                          => rake -f ci.rake test
mvn -q test                                   => mvn -q test
mvn compile                                   => mvn compile
mvn -B clean test -o package -e               => mvn -B clean test -o package
make -kf ci.mk test                           => make -kf ci.mk test
mvn verify -DskipTests                        => mvn verify
gradle :web:test                              => gradle :web:test
./gradlew build test                          => ./gradlew build test
./mvnw test                                   => ./mvnw test
swift test                                    => swift test
swift build -c release                        => swift build
dotnet test                                   => dotnet test
dotnet build                                  => dotnet build
docker compose up -d                          => docker compose up
docker compose -f ci.yml ps                   => docker compose -f ci.yml ps
docker compose logs web                       => docker compose logs
docker ps -a                                  => docker ps
docker logs web                               => docker logs
git commit -m "free shipping from 88"         => git commit
git -C web commit -m x                        => git -C web commit
git add api/total.py                          => git add
gh pr view 12                                 => gh pr view
gh pr list                                    => gh pr list
gh pr diff 12                                 => gh pr diff
gh pr checks 12                               => gh pr checks
gh issue view 7                               => gh issue view
gh issue list                                 => gh issue list
mkdir -p docs/more                            => mkdir
touch a.txt                                   => touch
./check.sh 300                                => ./check.sh
./check.sh --fast api                         => ./check.sh --fast api
tools/check.sh                                => tools/check.sh
./setup                                       => ./setup
`)) {
		line, want, _ := strings.Cut(strings.TrimSpace(line), "=>")
		line, want = strings.TrimSpace(line), strings.TrimSpace(want)
		l := shellsplit.Split(line)
		if len(l.Commands) == 0 {
			t.Errorf("%s: %+v", line, l.Rest)
			continue
		}
		args := l.Commands[0].Args
		c, why := Known.Cut(args)
		if got := strings.Join(c.Words, " "); got != want || why != "" {
			t.Errorf("%s: %q, %s; want %q", line, got, why, want)
			continue
		}
		if !slices.Equal(args[:len(c.Words)], c.Words) {
			t.Errorf("%s: %q is not what it begins with", line, c.Words)
		}
		for _, r := range Known.rows {
			if n, _, _ := r.reaches(args); n > 0 {
				used[r] = true
				break
			}
		}
	}
	for _, r := range Known.rows {
		if !used[r] {
			t.Errorf("no command above is for the line %q", strings.Join(r.words, " "))
		}
	}
}

// TestNoCut: these are asked about each time. What a rule would be about is more than anybody
// means who says yes to one of them.
func TestNoCut(t *testing.T) {
	for line := range strings.Lines(strings.TrimSpace(`
python3 -c 'print(1)'                         => python3 -c
python3 -u -c 'import a.b'                    => python3 -c
python3 -                                     => python3 -
python3                                       => python3
python3 -m pip install left-pad               => python3 -m
python3 tests                                 => python3 tests
python3 /tmp/a.py                             => python3 /tmp/a.py
python3 ../a.py                               => python3 ../a.py
.venv/bin/python -c 'import a.b'              => .venv/bin/python -c
.venv/bin/pip install left-pad                => .venv/bin/pip
/usr/bin/python3 a.py                         => /usr/bin/python3
bash                                          => bash
bash -c 'make test'                           => bash -c
bash -x check.sh                              => bash -x
/bin/zsh                                      => /bin/zsh
sh -c true                                    => sh -c
env make test                                 => env
xargs make                                    => xargs
sudo make test                                => sudo
find . -name '*.go' -delete                   => find
ssh shop.test ls                              => ssh
docker run app                                => docker run
npx left-pad                                  => npx left-pad
npx prettier a.json                           => npx prettier
prettier a.json                               => prettier a.json
npx                                           => npx
node -e 1.5                                   => node -e
make                                          => make
make -j4                                      => make -j4
make -f ci.mk                                 => make -f
make --eval 'a: ; true' test                  => make --eval
make --eval='a: ; true' --zz test             => make --eval=
make test -- deploy                           => make --
make -f - test                                => make -f
make -f- test                                 => make -f-
make --file=- test                            => make --file=
make test -f -                                => make -f
make test -kf -                               => make -kf
make test -kf-                                => make -kf-
docker compose -f - up                        => docker compose
go test -exec ./x.sh ./...                    => go -exec
go test ./... --exec=./x.sh                   => go --exec=
make test --ev='a: ; true'                    => make --ev=
make test 'PY=sh -c x'                        => make PY=
ruff check -                                  => ruff -
pytest tests -                                => pytest -
make 'PY=sh'                                  => make PY=
dotnet build -p:PreBuildEvent=x               => dotnet -p:PreBuildEvent=
mvn test -Dtest=CartTest deploy -q            => mvn deploy
mvn exec:exec test                            => mvn exec:exec
gradle test '' publish                        => gradle ''
go run https://shop.test/a                    => go run
bun run https://shop.test/a.js                => bun run
npm run                                       => npm run
npm install left-pad                          => npm install
npm install test                              => npm install
git push origin commit                        => git push
npm publish                                   => npm publish
./gradlew                                     => ./gradlew
./gradlew --init-script /tmp/a test           => ./gradlew --init-script
./mvnw deploy                                 => ./mvnw deploy
../check.sh                                   => ../check.sh
/work/shop/check.sh                           => /work/shop/check.sh
go install ./...                              => go install
go run                                        => go run
go run example.test/gen@latest                => go run
git                                           => git
git push origin main                          => git push
git stash                                     => git stash
git restore a.go                              => git restore
git checkout -- a.go                          => git checkout
git -c core.pager=less commit                 => git -c
rm a.txt                                      => rm
cp a b                                        => cp
mv a b                                        => mv
curl https://shop.test/                       => curl
jq . a.json                                   => jq
awk 1 a.txt                                   => awk
sed -i s/a/b/ a.txt                           => sed
tee a.txt                                     => tee
gh pr create                                  => gh pr
kubectl get secret                            => kubectl
time                                          => time
`)) {
		line, want, _ := strings.Cut(strings.TrimSpace(line), "=>")
		line, want = strings.TrimSpace(line), strings.TrimSpace(want)
		args := []string{line}
		if l := shellsplit.Split(line); len(l.Commands) > 0 {
			args = l.Commands[0].Args
		}
		if c, why := Known.Cut(args); c.Words != nil || why != want+notHere {
			t.Errorf("%s: kept %q, because %q; want %q", line, c.Words, why, want)
		}
	}
	if c, why := Known.Cut([]string{"git", "add"}[:1]); why == "" {
		t.Errorf("git alone: %q", c.Words)
	}
	if c, why := Known.Cut([]string{"make", "te\u202est"}); why == "" {
		t.Errorf("a target that reads the other way round: %q", c.Words)
	}
	if _, why := (*Table)(nil).Cut([]string{"make", "test"}); why == "" {
		t.Error("without a table there is something kept")
	}
}

// TestAllowed: what is kept lets run what would be kept for it, and no more: a target behind the
// one that was said yes to is another.
func TestAllowed(t *testing.T) {
	p := &execpolicy.Policy{Rules: []*execpolicy.Rule{Rule([]string{"make", "test"}), Rule([]string{"make", "-C", "web", "lint"}), Rule([]string{"mvn", "test"}),
		Rule([]string{"git", "commit"}), Rule([]string{"npm"}), Rule([]string{"rm"}), Rule([]string{"make", "test", "clean"}),
		{Pattern: [][]string{{"go"}, {"test", "vet"}}, Decision: execpolicy.Allow}, {Pattern: [][]string{{"touch"}}, Decision: execpolicy.Forbidden}}}
	for line, want := range map[string]string{
		"make test": "make test", "make test -j4": "make test", "make test V=1": "", "make test --": "make test", "make test clean": "make test clean",
		"make test deploy": "", "make test clean deploy": "", "make test -j4 deploy": "", "make test -- deploy": "", "make test --eval=x: lint": "", "make -j4 test": "",
		"make -C web lint": "make -C web lint", "make lint": "", "mvn test -DskipTests": "mvn test", "mvn test deploy": "", "mvn test -o deploy": "",
		"go test -exec x": "", "go vet ./... -vettool=x": "", "go test -v -race -- -exec": "go test|vet", "make test -f -": "", "make test -f ci.mk": "",
		"git commit -m x": "git commit", "git commit deploy": "git commit", "npm run build": "", "npm": "", "rm a.txt": "", // written in there by hand
		"go test ./...": "go test|vet", "go build": "", "touch a.txt": "",
	} {
		h, ok := Known.Allowed(p, strings.Fields(line), line)
		if h.Rule != want || ok != (want != "") || ok && h.Text != line {
			t.Errorf("%s: %+v, %v; want %q", line, h, ok, want)
		}
	}
	if _, ok := (*Table)(nil).Allowed(p, []string{"make", "test"}, ""); ok {
		t.Error("without a table something runs")
	}
}

// TestWhole: what was written in by hand may say more than it does.
func TestWhole(t *testing.T) {
	many := slices.Repeat([]string{"test"}, 101)
	for want, rules := range map[bool][][][]string{
		true:  {{{"make"}, {"test"}}, {{"git"}, {"add", "commit"}}, {{"mvn"}, {"clean"}, {"test"}}},
		false: {{{"npm"}}, {{"git"}, {"add", "push"}}, {{"git"}, {"commit"}, {"-m"}}, {{"make"}, many}},
	} {
		for _, pattern := range rules {
			r := &execpolicy.Rule{Pattern: pattern, Decision: execpolicy.Allow}
			if got := Known.Whole(r); got != want {
				t.Errorf("%s: %v", r, got)
			}
			if r.AnyCase = true; Known.Whole(r) {
				t.Errorf("%s, in any case", r)
			}
		}
	}
}

// named is a command of r's, with w for the words one chooses.
func named(r *row, w string) (args []string) {
	for _, word := range r.words {
		switch {
		case word == aFile:
			word = "./tools/check.sh"
		case word == aWord || word == words:
			word = w
		case strings.HasSuffix(word, words):
			word = "test"
		}
		args = append(args, word)
	}
	return args
}

// TestExamples: of each line, the one example is what the rule is about, and the other is not,
// whatever comes after what is kept.
func TestExamples(t *testing.T) {
	for _, r := range Known.rows {
		for _, args := range [][]string{named(r, "build"), named(r, "deploy"), append(named(r, "build"), "clean", "package")} {
			c, why := Known.Cut(args)
			if why != "" {
				t.Errorf("%q: %s", args, why)
				continue
			}
			p := &execpolicy.Policy{Rules: []*execpolicy.Rule{Rule(c.Words)}}
			if _, ok := Known.Allowed(p, c.More, ""); !ok {
				t.Errorf("%q is kept, and %q is none of it", c.Words, c.More)
			}
			if _, ok := Known.Allowed(p, c.Other, ""); ok {
				t.Errorf("%q is kept, and %q is of it", c.Words, c.Other)
			}
			if n := len(c.Words); len(c.Other) > n && slices.Contains(c.Words, c.Other[n]) {
				t.Errorf("%q is kept, and %q says so twice", c.Words, c.Other)
			}
			if n := len(c.Other) - 1; slices.Contains(r.words, aWord) && c.Other[n][0] == '-' {
				t.Errorf("%q is kept, and %q is no other script", c.Words, c.Other)
			}
			for _, example := range [][]string{c.More, c.Other} {
				if line := Line(example); len(example) > 0 {
					if l := shellsplit.Split(line); l.Rest != nil || !slices.Equal(l.Commands[0].Args, example) {
						t.Errorf("%s is not %q", line, example)
					}
				}
			}
		}
	}
}

// TestExampleOfNone: what would not run is what one may take for the same.
func TestExampleOfNone(t *testing.T) {
	for line, want := range map[string]string{
		"make test": "make test deploy", "make deploy": "make deploy clean", "npm run build": "npm run deploy", "npm run deploy": "npm run clean",
		"./ship.sh": "./ship.sh --force", "./ship.sh --dry-run": "./ship.sh", "./ship.sh api/ build": "./ship.sh", "./ship.sh build": "./ship.sh reset", "./ship.sh reset": "./ship.sh clean",
		"python3 manage.py test shop/": "python3 manage.py reset", "git commit -m x": "git push",
	} {
		if c, why := Known.Cut(strings.Fields(line)); why != "" || Line(c.Other) != want {
			t.Errorf("%s: not %q, want %q; %s", line, Line(c.Other), want, why)
		}
	}
}

// TestAnother: who said yes to the one is asked about the other. Lines that begin with a - are
// not even to be had from now on; of the rest, more is kept.
func TestAnother(t *testing.T) {
	for line := range strings.Lines(strings.TrimSpace(`
  make test                         => make test deploy
  make test                         => make -j4 test
- make test                         => make test -- deploy
- make test                         => make test PY=sh
- make test                         => make test 'SHELL=./x'
- make test                         => make test "PY=sh -c x;"
- make test                         => make test -j4 'CMD=x' -k
- make test                         => make 'PY=x' test
- make test                         => make test --eval='a: ; true'
- make test                         => make test --ev x
- make test                         => make test -E x
- make test                         => make test -n
- make test                         => make test -e
- make test                         => make test -i
- make test                         => make test -I vendor
  make test                         => make test -f other.mk
  make test                         => make test -fother.mk
  make test                         => make test --file other.mk
  make test                         => make test --makefile=other.mk
  make test                         => make test -C vendor/x
  make test                         => make test --directory vendor/x
  make test                         => make test -kf other.mk
- make test                         => make test -f -
- make test                         => make test -f-
- make test                         => make test -kf-
- make test                         => make test --file=-
- make test                         => make test -
- make deploy                       => make deploy -n
- just test                         => just test 'CMD=x'
- just test                         => just test --set CMD x
- just test                         => just test --shell ./x
  just test                         => just test -f other.just
- rake test                         => rake test 'TESTOPTS=-rx'
- rake test                         => rake test -r ./x
- rake test                         => rake test -e x
  rake test                         => rake test -f other.rb
- gradle test                       => gradle test -Px=y
- gradle test                       => gradle test -Dx=y
- gradle test                       => gradle test --scan
- gradle test                       => gradle test -I init.gradle
- gradle test                       => gradle test -x check
  gradle test                       => gradle test -p vendor
  gradle test                       => gradle test publish
- ./gradlew test                    => ./gradlew test --scan
- mvn test                          => mvn test deploy
- mvn verify                        => mvn verify deploy
- mvn compile                       => mvn compile exec:exec
- mvn test                          => mvn test exec:java -Dexec.mainClass=X
- mvn test                          => mvn test -Dexec.executable=sh
- mvn test                          => mvn test -DargLine=-javaagent:x.jar
- mvn test                          => mvn test -Djvm=./x
- mvn test                          => mvn test -Pship
  mvn test                          => mvn test -f web/pom.xml
  mvn test                          => mvn test package
- ./mvnw test                       => ./mvnw test deploy
- go test                           => go test -exec ./x.sh ./...
- go test                           => go test ./... --exec=./x.sh
- go test                           => go test -toolexec=./x ./...
- go test                           => go test -overlay=x.json ./...
- go test                           => go test -ldflags=-extld=./x ./...
- go test                           => go test -modfile=x.mod ./...
- go test                           => go test -coverprofile=main.go
- go test                           => go test -vex ./x
- go test                           => go test ./... -args -exec x
- go vet                            => go vet -vettool=./x
- go build                          => go build -ldflags=-s .
  go test                           => go test -C vendor ./...
  go run .                          => go run . wipe
  go run . serve                    => go run . wipe
  go run .                          => go run . -exec x
  go run ./cmd/x                    => go run ./cmd/y
- go run .                          => go run -exec ./x .
- npm run build                     => npm run build --script-shell=./x
- npm run build                     => npm run build --userconfig x.npmrc
  npm run build                     => npm run build --prefix vendor
  npm run build                     => npm run build -w web
  npm run cli -- show               => npm run cli -- wipe
  npm run cli                       => npm run cli wipe
  npm run cli                       => npm run cli -- --force
  npm run cli                       => npm run cli 'MODE=x'
- npm ci                            => npm ci --registry=https://shop.test
- npm test                          => npm test --registry=https://shop.test
- npm run build                     => npm run build --registry https://shop.test
  yarn run cli show                 => yarn run cli wipe
- npx tsc                           => npx tsc --outDir web
- npx eslint                        => npx eslint -o web/main.js .
- npx eslint                        => npx eslint --rulesdir x .
  npx eslint                        => npx eslint -c other.js .
- npx prettier --check              => npx prettier --check --write .
- cargo test                        => cargo test --config x
  cargo test                        => cargo test --manifest-path vendor/Cargo.toml
  cargo test                        => cargo test -- --logfile a
  cargo run -- show                 => cargo run -- wipe
  cargo run                         => cargo run wipe
  cargo run                         => cargo run --bin other
- pytest                            => pytest --pastebin=all
- pytest                            => pytest --past all
- pytest                            => pytest --basetemp=web
- pytest                            => pytest -p x
- pytest                            => pytest -c other.ini
- pytest                            => pytest -xc other.ini
- pytest                            => pytest --junitxml=src/a.py
- python3 -m pytest                 => python3 -m pytest --basetemp=web
- mypy                              => mypy --python-executable ./x .
- mypy                              => mypy --install-types
- ruff check                        => ruff check --output-file=a.py
- bundle exec rspec                 => bundle exec rspec -r ./x
- swift build                       => swift build -Xswiftc -x
- dotnet build                      => dotnet build -p:PreBuildEvent=x
- docker compose up                 => docker compose up -d --renew-anon-volumes
- docker compose up                 => docker compose up -V
- docker compose up                 => docker compose up -dV
- git commit                        => git commit --no-verify -m x
- git commit                        => git commit -nm x
- git commit                        => git commit -F .env
  git commit                        => git commit -C HEAD
- git add                           => git add -f .env
- gh pr view                        => gh pr view 12 --json title --jq '$ENV'
- gh issue view                     => gh issue view 12 --json title -q '$ENV'
- gh pr list                        => gh pr list --web
- make test                         => make test '' deploy
- make test                         => make test '' 'SHELL=./x'
- make test                         => make '' test
- just test                         => just test '' deploy
- rake test                         => rake test '' deploy
- gradle test                       => gradle test '' publish
- mvn test                          => mvn test '' deploy
- npm run build                     => npm run build '' --script-shell=./x
- npm run build                     => npm run '' build
- npm test                          => npm test '' wipe
- yarn run cli                      => yarn run cli '' wipe
- python3 manage.py test            => python3 manage.py test '' flush
- python3 manage.py test            => python3 manage.py '' flush
- ./check.sh                        => ./check.sh '' wipe
- go test                           => go test '' -exec ./x
- pytest                            => pytest '' --basetemp=web
- git commit                        => git commit '' -F .env
- git add                           => git add a.txt '' -f .env
  make test                         => make test ' ' deploy
- gh pr view                        => gh pr view https://x.test/other/repo/pull/1
- gh pr view                        => gh pr view -- https://x.test/other/repo/pull/1
- gh issue view                     => gh issue view https://x.test/other/repo/issues/1
- go test                           => go test -v https://x.test/a
  python3 a.py                      => python3 a.py https://x.test/a
- pytest                            => pytest @args.txt
- npx tsc                           => npx tsc @args.txt
- mypy                              => mypy -- @args.txt
  python3 a.py                      => python3 a.py @args.txt
  python3 manage.py                 => python3 manage.py flush
  python3 manage.py test            => python3 manage.py flush --no-input
  python3 manage.py test            => python3 manage.py
  python3 manage.py test            => python3 manage.py test shop
  python3 tools/db.py show          => python3 tools/db.py drop
  python3 tools/db.py a.db          => python3 tools/db.py a.db drop
  python3 tools/db.py a.db          => python3 tools/db.py --force a.db
  python3 tools/db.py a.db          => python3 tools/db.py a.db 'drop table orders'
  python3 tools/db.py a.db          => python3 tools/db.py a.db mode=drop
  python3 tools/db.py a.db          => python3 tools/db.py a.db -
  python3 tools/db.py --out a.csv   => python3 tools/db.py --out b.csv
  ./dev.sh up                       => ./dev.sh down -v
  ./dev.sh db show                  => ./dev.sh db drop
  ./deploy.sh --dry-run             => ./deploy.sh
  ./deploy.sh                       => ./deploy.sh --now
  ./check.sh                        => ./check.sh 清空
  bash tools/dev.sh up              => bash tools/dev.sh reset
  node cli.js build                 => node cli.js publish
`)) {
		said, line, _ := strings.Cut(strings.TrimSpace(line), "=>")
		said, never := strings.CutPrefix(strings.TrimSpace(said), "- ")
		said, line = strings.TrimSpace(said), strings.TrimSpace(line)
		c, why := Known.Cut(strings.Fields(said))
		p := &execpolicy.Policy{Rules: []*execpolicy.Rule{Rule(c.Words)}}
		if _, ok := Known.Allowed(p, strings.Fields(said), said); !ok {
			t.Errorf("%s: it does not run: %s", said, why)
		}
		l := shellsplit.Split(line)
		args := strings.Fields(line)
		if len(l.Commands) > 0 && l.Rest == nil {
			args = l.Commands[0].Args
		}
		if h, ok := Known.Allowed(p, args, line); ok {
			t.Errorf("%s: it runs, for %s was said yes to", line, h.Rule)
		}
		if c, why := Known.Cut(args); (why != "") != never {
			t.Errorf("%s: kept %q, %q", line, c.Words, why)
		}
	}
}

// TestNothingHides: what is asked about still is with more words in front of it, in every line of
// the table. An empty one once ended the look at what follows.
func TestNothingHides(t *testing.T) {
	asked := 0
	for _, r := range Known.rows {
		said := named(r, "test")
		p := &execpolicy.Policy{Rules: []*execpolicy.Rule{Rule(said)}}
		for _, tail := range []string{"--zz", "-Z", "--zz=x", "PY=sh", "deploy", "https://x.test/a", "@args.txt", "-"} {
			if _, ok := Known.Allowed(p, append(slices.Clone(said), tail), ""); ok {
				continue // a file called deploy, for go test
			}
			for _, front := range [][]string{{""}, {" "}, {"", ""}, {"a.txt"}, {"./a.txt", ""}, {"-", ""}, {"12"}} {
				asked++
				args := slices.Concat(said, front, []string{tail})
				if _, ok := Known.Allowed(p, args, ""); ok {
					t.Errorf("%q runs, and without %q it would not", args, front)
				}
			}
		}
	}
	if asked < 1000 {
		t.Errorf("only %d were looked at", asked)
	}
}

// TestSame: what follows makes no difference here.
func TestSame(t *testing.T) {
	for line := range strings.Lines(strings.TrimSpace(`
make test                 => make test -k -j4 --no-print-directory
make test                 => make test -sj
go test                   => go test -v -race -count=1 -run X -timeout 30s ./...
go test                   => go test ./... -- -exec
prettier --write          => prettier --write --cache a.json
prettier --check          => prettier --check --cache a.json
go build                  => go build -o bin/app -tags x .
npm run build             => npm run build --silent
npm run test              => npm run test -- src/cart.test.js
npm test                  => npm test src/cart.test.js
yarn test                 => yarn test src/cart.test.js
mvn test                  => mvn test -Dtest=CartTest -q -DskipITs=true
rake test                 => rake test --trace
gradle test               => gradle test --tests CartTest
swift build               => swift build -c release
dotnet test               => dotnet test --no-build -c Release
cargo test                => cargo test cart --release -p shop
pytest                    => pytest -xvv -k cart --tb=short api
python3 -m pytest         => python3 -m pytest --last-failed -ra
docker compose up         => docker compose up -d --build web
docker compose logs       => docker compose logs -f --tail=20 web
docker logs               => docker logs -fn 20 web
git commit                => git commit -am "free shipping from 88"
git commit                => git commit -m "mode=-x" -- a.txt
git commit                => git commit -m --no-verify
git commit                => git commit --amend --no-edit
git add                   => git add -A
gh pr view                => gh pr view 12 --comments --json title
gh pr list                => gh pr list -s all -L 5
mkdir                     => mkdir -p docs/more
python3 tools/ft2m.py     => python3 tools/ft2m.py data/a.csv data/b.csv 12
./check.sh                => ./check.sh 3000 api/total.py
python3 manage.py test    => python3 manage.py test api/tests
`)) {
		said, line, _ := strings.Cut(strings.TrimSpace(line), "=>")
		said, line = strings.TrimSpace(said), strings.TrimSpace(line)
		p := &execpolicy.Policy{Rules: []*execpolicy.Rule{Rule(strings.Fields(said))}}
		if _, ok := Known.Allowed(p, shellsplit.Split(line).Commands[0].Args, line); !ok {
			_, why := Known.Cut(shellsplit.Split(line).Commands[0].Args)
			t.Errorf("%s: it is asked about, though %s was said yes to: %s", line, said, why)
		}
	}
}

// TestOptions: in each line an option runs if it is among those that may follow, and no other
// does, whichever line it is from, wherever it stands.
func TestOptions(t *testing.T) {
	all := map[string]takes{"--nobody-knows": nothing, "-Z": value}
	for _, r := range Known.rows {
		maps.Copy(all, r.free)
		maps.Copy(all, r.among)
	}
	for _, r := range Known.rows {
		said := named(r, "build")
		p := &execpolicy.Policy{Rules: []*execpolicy.Rule{Rule(said)}}
		if _, ok := Known.Allowed(p, said, ""); !ok {
			t.Fatalf("%q does not run", said)
		}
		for o := range all {
			if !r.long && o[1] != '-' && len(o) > 2 { // -run is -r un there
				continue
			}
			for _, behind := range [][]string{{o, "8"}, {o + "=8"}, {"a/b", o, "8"}} {
				takes, may := r.free[o]
				may = may && (takes != nothing || behind[0] != o+"=8")
				if strings.HasSuffix(r.words[len(r.words)-1], words) { // there 8 is a target, and so is a/b
					if behind[0] == "a/b" || may && takes != value && behind[0] == o {
						continue
					}
				}
				args := append(slices.Clone(said), behind...)
				if _, ok := Known.Allowed(p, args, ""); ok != may {
					t.Errorf("%q: runs: %v, for %q was said yes to", args, ok, said)
				}
			}
		}
	}
}

func TestParse(t *testing.T) {
	for table, want := range map[string]string{
		"make | |":                      "want: words",
		" | | a | b":                    "name of a program",
		"… | | a | b":                   "any program",
		"make …… x | | a | b":           "is the last",
		"make … | j | a | b":            "is no option",
		"make … | | | b":                "what the user is shown",
		"make … | --a=b= | a | b":       "is no option",
		"make … | -j | a | b\nx|y|":     "want: words",
		"make … | | a | b\n+ mak | -x":  `no line above for "mak"`,
		"make … | | a | b\n+ | -x":      `no line above for ""`,
		"make … | | a | b\n+ make | x":  "is no option",
		"+ make | -x\nmake … | | a | b": `no line above for "make"`,
		"(a,b)…… | | a | b":             "any program",
	} {
		if _, err := Parse(table); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", table, err, want)
		}
	}
	a, err := Parse("# mine\nshopctl check | -v | --all | shopctl ship")
	if err != nil {
		t.Fatal(err)
	}
	if c, why := a.Cut([]string{"shopctl", "-v", "check", "12"}); why != "" || strings.Join(c.Words, " ") != "shopctl -v check" {
		t.Errorf("a line of one's own: %q, %s", c.Words, why)
	}
}
