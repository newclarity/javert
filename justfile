# Javert development tasks

# Fetch newclarity modules straight from GitHub, never through Go's public
# proxy or checksum database, which keep every version they see.
export GOPRIVATE := "github.com/newclarity/*"

# Show available commands
help:
    @just --list

# Vet and run all tests; the real sites are tested if they have been fetched
test:
    go vet ./...
    go test ./...

# Test on copies of every site in testsites.txt; a missing one is a failure
test-sites:
    JAVERT_NEED_TEST_SITES=1 go test . ./engine ./test -run 'Site' -count 1 -v

# Clone the sites in testsites.txt (and .work/testsites.txt) into .work/test-sites, or update them
fetch-test-sites:
    #!/usr/bin/env bash
    failed=0
    mkdir -p .work/test-sites
    while read -r name repo _; do
        case "${name}" in ''|'#'*) continue ;; esac
        dir=".work/test-sites/${name}"
        echo "${name}"
        if [ -d "${dir}/.git" ]; then
            git -C "${dir}" pull -q --ff-only </dev/null || failed=1
        else
            git clone -q --depth 1 "${repo}" "${dir}" </dev/null || failed=1
        fi
    done < <(cat testsites.txt .work/testsites.txt 2>/dev/null)
    exit "${failed}"

# Try random front matter edits for a while, looking for one that goes wrong
fuzz time="60s":
    go test ./frontmatter -run '^$' -fuzz FuzzSet -fuzztime {{time}}
