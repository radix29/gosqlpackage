#!/usr/bin/env bash
# Builds the SQL projects here into ../packages/projects with Microsoft.Build.Sql,
# on a host with the .NET SDK reached over ssh (Windows, cmd as its shell).
#   dac/testdata/projects/build.sh <host> [project ...]     default: all of them
set -euo pipefail
host=${1:?usage: build.sh <ssh host with the .NET SDK> [project ...]}
shift
here=$(cd "$(dirname "$0")" && pwd)
# Not the home directory: a project reference records its path in model.xml.
dir='C:\gosmo_dac_projects'
theirs=rust-sqlpackage
cd "$here"
if [ $# = 0 ]; then
	set -- shop app principals broker $(cd $theirs && ls -d */ | tr -d /)
fi
ssh "$host" "(if exist $dir rd /s /q $dir) & mkdir $dir" >/dev/null
tar -cf - shop app principals broker -C $theirs $(cd $theirs && ls -d */) | ssh "$host" "tar -xf - -C $dir"
mkdir -p ../packages/projects
new=$(mktemp)
trap 'rm -f "$new"' EXIT
for p in "$@"; do
	ssh -n "$host" "cd $dir && dotnet build $p -c Release --nologo"
	# The package is named after the project file, not its folder.
	name=$(basename "$(ls {,$theirs/}"$p"/*.sqlproj 2>/dev/null)" .sqlproj)
	ssh -n "$host" "cd $dir && tar -cf - -C $p/bin/Release $name.dacpac" | tar -xOf - >"$new"
	mv "$new" "../packages/projects/$p.dacpac"
done
ssh -n "$host" "rd /s /q $dir"
