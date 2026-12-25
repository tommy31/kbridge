# Groups conventional commits into the sections of a release note.
# Input: one commit per line, "<hash><TAB><subject>". Output: Markdown.
# A commit whose type has no section (chore, ci, refactor, style, test) is left out:
# it changes nothing for a user.

BEGIN {
	FS = "\t"
	count = split("breaking feat fix perf docs deps", order, " ")
	title["breaking"] = "Breaking changes"
	title["feat"] = "Features"
	title["fix"] = "Fixes"
	title["perf"] = "Performance"
	title["docs"] = "Documentation"
	title["deps"] = "Dependencies"
}

# The subject is "<type>(<scope>)!: <description>", scope and "!" being optional.
match($2, /^[a-z]+(\([^)]*\))?!?: /) {
	head = substr($2, 1, RLENGTH - 2)
	description = substr($2, RLENGTH + 1)

	type = head
	sub(/[(!].*/, "", type)
	scope = ""
	if (match(head, /\([^)]*\)/))
		scope = substr(head, RSTART + 1, RLENGTH - 2)

	section = type
	if (head ~ /!$/)
		section = "breaking"
	else if (type == "chore" && scope == "deps")
		section = "deps"
	if (!(section in title))
		next

	line = "- " description " (" $1 ")"
	if (scope != "" && section != "deps")
		line = "- **" scope "**: " description " (" $1 ")"
	lines[section] = lines[section] line "\n"
}

END {
	for (i = 1; i <= count; i++) {
		section = order[i]
		if (section in lines) {
			printf "## %s\n\n%s\n", title[section], lines[section]
			printed = 1
		}
	}
	if (!printed)
		print "No change that a user can see.\n"
}
