#!/bin/bash
# Give every tracked file an mtime derived from its content, so Go's test
# cache can replay a CI run from the previous one.
#
# Go keys a cached test result on the files the test opened, hashed by
# size and mtime, not content. actions/checkout writes every file fresh,
# so in CI every test that reads a repo file (testdata, embedded assets,
# docs) misses the cache on every run. Here a file's mtime comes from its
# git blob hash, so unchanged content keeps the same mtime from run to run
# and changed content gets a new one. Directories, whose listings Go also
# hashes, all get one fixed mtime. .git and HEAD get the fixed time too.
#
# Run after checkout and before any test. Refuses a tree with uncommitted
# changes so edited files never keep an old mtime.
set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
	echo "content-mtimes: the tree has uncommitted changes; run it on a clean checkout" >&2
	git status --short --untracked-files=no >&2
	exit 1
fi

git ls-files -s -z | perl -MTime::HiRes=utime -0 -ne '
	chomp;
	my ($meta, $path) = split /\t/, $_, 2;
	my (undef, $sha) = split / /, $meta;
	next if -l $path || ! -f $path;
	my $t = 978307200 + hex(substr($sha, 0, 7)) + hex(substr($sha, 7, 5)) / 1048576;
	utime($t, $t, $path) or die "utime $path: $!\n";
'

perl -MFile::Find -e '
	find({ no_chdir => 1, wanted => sub {
		if ($_ eq "./.git") { $File::Find::prune = 1; return }
		utime(978307200, 978307200, $_) or die "utime $_: $!\n" if -d $_ && ! -l $_;
	} }, ".");
'

git update-index -q --refresh
perl -e 'for (@ARGV) { utime(978307200, 978307200, $_) or die "utime $_: $!\n" }' \
	"$(git rev-parse --git-path HEAD)" .git
