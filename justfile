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

# Build the pages that the service shows, after a change in web/gui
gui: web-packages
    cd web && npm run check && npm test && npm run build:gui

# Use the GUI in a real Chrome, on temporary copies of the test sites
test-gui shots="":
    node web/e2e/gui.mjs {{shots}}

# Write, save and delete posts in the GUI, on a site made for it and on copies of the test sites
test-gui-saving shots="":
    node web/e2e/saving.mjs {{shots}}

# Use the preview in the GUI, with Hugo
test-gui-preview shots="":
    node web/e2e/preview.mjs {{shots}}

# Change topics, tags and many posts in the GUI, undo it, and compare all files
test-gui-plans shots="":
    node web/e2e/plans.mjs {{shots}}

# Check that copies of sites cannot reach the real ones, and that others are refused
test-safety:
    node web/e2e/safety.mjs

# Publish in the GUI, from copies that push only to a temporary folder
test-gui-publish shots="":
    node web/e2e/publish.mjs {{shots}}

# Set up staging and publish to it in the GUI, from copies that push only to a temporary folder
test-gui-staging shots="":
    node web/e2e/staging.mjs {{shots}}

# Back up and restore in the GUI, from copies that push only to a temporary folder
test-gui-backup shots="":
    node web/e2e/backup.mjs {{shots}}

# Get newer commits from the remote in the GUI, from repositories in a temporary folder
test-gui-newer shots="":
    node web/e2e/newer.mjs {{shots}}

# Move the addresses of live posts in the GUI, with Hugo, and undo it
test-gui-moves shots="":
    node web/e2e/moves.mjs {{shots}}

# Use the list of sites in the GUI, with pictures of home pages
test-gui-sites shots="":
    node web/e2e/sites.mjs {{shots}}

# Edit all kinds of front matter in the GUI, with Hugo
test-gui-fields shots="":
    node web/e2e/fields.mjs {{shots}}

# Change a site's files behind the back of the GUI, and measure typing meanwhile
test-gui-outside shots="":
    node web/e2e/outside.mjs {{shots}}

# Measure how long a change outside Javert takes to the screen, for several ways to change files
test-gui-outside-times:
    node web/e2e/outside-times.mjs

# Use the list of dead links in the GUI; no other site is asked
test-gui-links shots="":
    node web/e2e/links.mjs {{shots}}

# Use a site with several languages, and edits made straight in the database, in the GUI
test-gui-edges:
    node web/e2e/edges.mjs

# Build the browser extension, into web/extension/.output
extension: web-packages
    cd web && npm run build:extension

# Use the built extension in a real Chrome
test-extension shots="":
    node web/e2e/extension.mjs {{shots}}

# Try the GUI and the extension in a Chrome window of their own, on temporary copies of the given sites, or of the test sites
try *sites:
    @out=$({ cd web && npm ci --no-audit --no-fund && npm run build:extension; } 2>&1) || { echo "$out"; exit 1; }
    @node web/e2e/try.mjs {{sites}}

[private]
web-packages:
    cd web && npm ci --no-audit --no-fund
