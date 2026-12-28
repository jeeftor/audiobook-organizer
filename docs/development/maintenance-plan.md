# Design and maintenance plan after v0.15.0

v0.15.0 delivers the server folder picker and release fixes. Keep follow-up features small enough to verify on their own. Every change that moves books must keep dry-run read-only, reject overwrites, and preserve undo compatibility.

## Web UI settings and credentials

[Issue #220](https://github.com/jeeftor/audiobook-organizer/issues/220) covers two different persistence needs. Start with an explicit **Save settings** action for the source and output paths, layout, metadata mode, and rename template. Use a server-side settings file configured by the operator. Keep the mounted startup YAML as the configuration source for container deployments that manage its contents externally.

The initial design should make explicit flags take precedence over saved settings and use startup YAML as the baseline for fields with no saved override. Validate the full profile before writing it. Use an atomic replacement and keep the previous profile readable if the write fails. Preview and run continue to use the current form values.

Handle Audiobookshelf credentials separately. Prefer a server-side token file or deployment-managed secret. Keep tokens out of startup responses, profile exports, and browser storage. The UI can report whether a credential is configured and provide an explicit replacement flow.

Acceptance should cover restart, an unwritable configuration location, rejected input, and a real Audiobookshelf connection. Start with one persistent profile per server. Multiple named profiles can follow if users need them.

## Layouts for rotating authors

For [#219](https://github.com/jeeftor/audiobook-organizer/issues/219), first verify whether a custom template can already express the requested layout. If it cannot, add a series-first option that groups series volumes by series and keeps standalone titles under the author. Preserve the existing author-first defaults.

Selecting a primary author from the earliest volume requires library-wide grouping and a decision about missing volumes, duplicate series names, and inconsistent metadata. Defer that option until the simpler layout has real library feedback. Preview acceptance should include a rotating-author series, a standalone title, collision handling, and an undo run on fixtures.

## Processing feedback

For [#214](https://github.com/jeeftor/audiobook-organizer/issues/214), collect the reporter's failing case and verify the exact TUI path. Show counts and per-file failure reasons together on completion. If users need to share the details, add an explicit export of the run report with credential redaction. Keep the report separate from the undo log. An export should be the only write caused by a user's explicit export action after a dry-run.

For [#210](https://github.com/jeeftor/audiobook-organizer/issues/210), validate the chapter-search workflow against real chapter metadata before proposing a file format. An opt-in export can be evaluated independently of organization and rename. For [#180](https://github.com/jeeftor/audiobook-organizer/issues/180), review the old docs branch and carry over only the watermark asset and stylesheet changes required by the live Starlight site.

## Release and dependency maintenance

- Keep the static documentation build and the embedded application bundle independently verifiable. Consider separate dependency manifests so audits and upgrades can target one surface at a time. The v0.15.0 lockfile audit found zero production findings and seven remaining development findings in the static site's SVG and Markdown dependencies. Recheck those against the next supported Astro and Starlight versions.
- For each release, check the tag, checksum a published archive, verify the binary's version and build date, and verify the OCI image revision and supported platforms. Test the exact embedded UI bundle, including tokenless startup and configured browse roots.
- Keep the fast browser reload test from [#208](https://github.com/jeeftor/audiobook-organizer/pull/208) in pull-request CI. Verify actual elapsed time in an isolated Docker check that can run on demand.
- Audit the updater before changing its installer. Confirm how the existing library selects and installs the archive, then verify the selected platform asset against release metadata before replacing the executable. Test failure and rollback with local fixtures and exercise the existing package-manager paths. The current module graph imports an obsolete OpenPGP package through the updater's GitHub client. [Go advisory](https://pkg.go.dev/vuln/GO-2026-5932)
- Triage the SonarCloud branch gate by workflow and runtime surface. Prioritize unverified downloads and install scripts in CI. Verify production reachability and document any accepted findings with a reason rather than weakening the quality gate.
