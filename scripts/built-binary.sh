# Sourced by the packaging scripts, which run in the repository folder.
# Prints the path of PROGRAM built by build-release.sh, or fails: the packages
# are made from .work/build without building again. A package is named after
# VERSION, so an executable built before VERSION changed must not go into it.
# collect-licenses.sh checks the OS and the CPU.
built_binary() { # PROGRAM OS ARCH
    local path=".work/build/$1-$2-$3"
    [[ "$2" != windows ]] || path="$path.exe"
    if [[ ! -f "$path" ]]; then
        echo "Run bash scripts/build-release.sh $2 $3 first: $path does not exist." >&2; return 1
    elif [[ "$path" -ot VERSION ]]; then
        echo "Run bash scripts/build-release.sh $2 $3 again: $path is older than VERSION." >&2; return 1
    fi
    printf '%s' "$path"
}
