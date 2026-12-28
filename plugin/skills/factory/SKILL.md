---
name: factory
description: Diagnose whether kitt's plugin reached this session - reads the plugin's version and a marker file from the plugin's own folder, and looks for kitt skills that came another way. Changes nothing. Only when a task or a person names this skill (kitt-cloud:factory in a cloud scheduled task, kitt:factory in a local session).
---

# Did the plugin reach this session?

A diagnosis, nothing else: read, report, change nothing. Create no file, no branch, no commit, and install nothing.

The plugin's folder is `${CLAUDE_PLUGIN_ROOT}`. If that is not an absolute path (it still reads like a variable), the plugin's path did not reach the skill: report `BLOCKED`, with that as the reason. Do not search the disk for the files instead.

## 1. The plugin itself

Read these two files, by exactly these paths:

- `${CLAUDE_PLUGIN_ROOT}/.claude-plugin/plugin.json`: note `name` and `version`
- `${CLAUDE_PLUGIN_ROOT}/skills/factory/marker.json`: note `marker`

Copy the values from the files. A value you did not read just now is `not read`, never a guess.

## 2. Did a skill come another way?

A copy in the repo or in the home folder would make the result worthless. Run this in the repo's root and keep its output:

```bash
git rev-parse HEAD
git status --short
echo "-- kitt skills in the repo"
git ls-files | grep -iE '(^|/)skills/(.*kitt|factory/)|(^|/)\.claude-plugin/' || echo none
echo "-- marketplaces and plugins in the repo's settings"
grep -nE 'extraKnownMarketplaces|enabledPlugins' .claude/settings.json .claude/settings.local.json 2>/dev/null || echo none
echo "-- skills copied into the home folder"
ls -d ~/.claude/skills/*kitt* ~/.claude/skills/factory 2>/dev/null || echo none
```

## 3. The report

End with this block, filled in, and nothing after it:

```
KITT FACTORY DIAGNOSIS
status:        OK | BLOCKED
plugin:        <name> <version>
marker:        <marker>
plugin folder: <the absolute path>
repo commit:   <sha>
other copies:  none | <what step 2 found>
reason:        <only when BLOCKED: the step that failed and its exact error>
```

`OK` needs all of it: both files read from the plugin's folder, and no other copy found. Anything else is `BLOCKED`.
