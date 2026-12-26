#!/usr/bin/env bash
# Write the third-party notices for the Swagger UI in swagger-ui/ to standard output.
#
#   bash notices.sh <version> <work directory> >notices.new
#
# When it ends with status 0, notices.new takes the place of swagger-ui/THIRD-PARTY-NOTICES.txt.
#
# The source maps in Swagger UI's npm package are from another build than its files, so they can't say what the files
# hold. This script therefore builds that release from its source with source maps, in the work directory, which has to be
# new or empty. It stops when the build doesn't give the script and the stylesheet that lie in swagger-ui/. The build runs
# code of that release and of the packages it is built with, so a container is the place for it. It needs bash 4.4, GNU
# sed and base64, node, npm, curl, jq, openssl, about 1.3 GB of memory and a connection to GitHub and the npm registry,
# and it leaves the work directory as it is.
set -euo pipefail
# Without this, a command that fails inside $( ) does not stop the script.
shopt -s inherit_errexit
export LC_ALL=C
[ $# -eq 2 ] || { echo "usage: notices.sh <version> <work directory>" >&2; exit 64; }
version=$1
here=$(cd "$(dirname "$0")" && pwd)
stop() { echo "notices.sh: $1" >&2; exit 1; }
mkdir -p "$2"
[ -z "$(ls -A "$2")" ] || stop "$2 is not empty"
cd "$2"

curl -sSfL "https://codeload.github.com/swagger-api/swagger-ui/tar.gz/refs/tags/v$version" | tar -xz --strip-components=1
# No package's own install script runs.
CYPRESS_INSTALL_BINARY=0 npm ci --ignore-scripts --no-audit --no-fund >&2
# The release builds its script without a source map, so this asks for one.
cat >with-maps.js <<'END'
const config = require("./webpack/bundle.js")
config.devtool = "source-map"
module.exports = config
END
export NODE_ENV=production BABEL_ENV=production
BROWSERSLIST_ENV=isomorphic-production node_modules/.bin/webpack --config with-maps.js >&2
BROWSERSLIST_ENV=browser-production node_modules/.bin/webpack --config webpack/stylesheets.js >&2
# The release's own build of the stylesheet ends with this.
sed -i 's/\*zoom/zoom/g' dist/swagger-ui.css

# A build stamps its commit and time into the script, and a source map adds a comment that names it.
plain() {
	sed -E -e 's/GIT_COMMIT:"[^"]*",GIT_DIRTY:[^,]*,BUILD_TIME:"[^"]*"/STAMP/' -e '/^\/\/# sourceMappingURL=/d' \
		-e 's#/\*\# sourceMappingURL=[^*]*\*/##' "$1" | tr -d '\n'
}
for file in swagger-ui-bundle.js swagger-ui.css; do
	cmp -s <(plain "dist/$file") <(plain "$here/swagger-ui/$file") ||
		stop "the build of $version doesn't give the $file in swagger-ui/"
done

# Unpack a package of the npm registry into vendored/ and say where, after checking it against the hash that the registry
# gives for that version. npm itself won't fetch it here, because the release's own settings forbid it.
fetch() {
	local name=$1 directory=vendored/$1 manifest
	manifest=$(curl -sSfL "https://registry.npmjs.org/$name/$2")
	mkdir -p "$directory"
	curl -sSfL -o "$directory.tgz" "$(jq -r .dist.tarball <<<"$manifest")"
	[ "sha512-$(openssl dgst -sha512 -binary "$directory.tgz" | base64 -w0)" = "$(jq -r .dist.integrity <<<"$manifest")" ] ||
		stop "$name $2 doesn't have the hash that the registry gives"
	tar -xzf "$directory.tgz" -C "$directory" --strip-components=1
	echo "$directory"
}

# The directories of the packages that the two files hold.
directories() {
	# Those that the source maps name.
	jq -r '.sources[]' dist/swagger-ui-bundle.js.map dist/swagger-ui.css.map | sed -E 's#^.*/\./##' |
		grep -oE '^.*node_modules/(@[^/]+/[^/]+|[^/]+)'
	# Those that the build's size log names. It can name a package whose code the minifier then dropped.
	sed -E -e 's/^ *//' -e '/^<self>/d' -e 's#^([^:]+):.*#node_modules/\1#' dist/log.bundle-sizes.swagger-ui.txt
	# webpack's runtime code is part of the script.
	if jq -e 'any(.sources[]; contains("/webpack/runtime/"))' dist/swagger-ui-bundle.js.map >/dev/null; then
		echo node_modules/webpack
	fi
	# Those whose banners the stylesheet carries, such as "/*! name v1.2.3 | ...". A package can hold a copy of another,
	# which is then fetched at the version that the banner names.
	{ grep -oE '/\*! [a-z0-9.-]+ v[0-9.]+' dist/swagger-ui.css || true; } | sort -u | while read -r _ name banner; do
		directory=node_modules/$name
		if [ "$(jq -r .version "$directory/package.json" 2>/dev/null)" != "${banner#v}" ]; then
			directory=$(fetch "$name" "${banner#v}")
		fi
		echo "$directory"
	done
}

mit_licence() {
	cat <<'END'
Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated
documentation files (the "Software"), to deal in the Software without restriction, including without limitation the
rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit
persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the
Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE
WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR
OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
END
}

# What a package ships about its licence, with the licence's text where it ships none.
terms() {
	local directory=$1 licence=$2 files file
	files=$({
		find "$directory" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' \)
		[ ! -d "$directory/LICENSES" ] || find "$directory/LICENSES" -type f
	} | sort)
	if [ -n "$files" ]; then
		while read -r file; do
			printf -- '--- %s\n\n' "${file#"$directory"/}"
			tr -d '\r' <"$file"
			printf '\n'
		done <<<"$files"
		return
	fi
	printf 'The package ships no licence file. Its package.json names the licence %s.\n' "$licence"
	find "$directory" -maxdepth 1 -type f -iname 'readme*' -exec grep -ihE '^copyright' {} + | sed 's#<br/>##' ||
		echo "It ships no copyright line either."
	printf '\n'
	case $licence in
	MIT) mit_licence ;;
	# Swagger UI's own licence file is the text of this licence.
	Apache-2.0) cat "$here/swagger-ui/LICENSE" ;;
	*) stop "$directory ships no licence file, and there is no text for $licence here" ;;
	esac
}

cat <<END
Third-party notices for swagger-ui-bundle.js and swagger-ui.css beside this file.

The two files are those of Swagger UI $version, which is under the Apache License 2.0, in LICENSE and NOTICE beside this
file. They also hold code of the packages below. Each block names the packages that ship the same text, and then gives
that text. The packages are those that the source maps and the size log of a build of that release name, webpack for its
runtime code, and those whose banners the stylesheet carries. A package's text can cover more than the two files hold. The
Academic Free License in ApiDOM's, for example, is for a part of ApiDOM that isn't in them.
END

# The packages in the order of their names, each once.
packages=$(directories | sort -u | while read -r directory; do
	printf '%s\t%s\n' "$(jq -r .name "$directory/package.json")" "$directory"
done | sort)
declare -A headings texts
order=()
while IFS=$'\t' read -r name directory; do
	manifest=$directory/package.json
	licence=$(jq -r '(.license // .licenses) | if type == "array" then map(.type) | join(" OR ")
		elif type == "object" then .type else . end' "$manifest")
	author=$(jq -r '.author | if type == "object" then [.name, (.email // empty | "<\(.)>")] | join(" ")
		else . // "" end' "$manifest")
	heading="$name $(jq -r .version "$manifest"), $licence${author:+, by $author}"
	text=$(terms "$directory" "$licence")
	key=$(sha256sum <<<"$text")
	[ -n "${texts[$key]+listed}" ] || { order+=("$key") && texts[$key]=$text; }
	headings[$key]+=$heading$'\n'
done <<<"$packages"

rule=$(printf '=%.0s' {1..100})
for key in "${order[@]}"; do
	printf '\n%s\n%s%s\n\n%s\n' "$rule" "${headings[$key]}" "$rule" "${texts[$key]}"
done
