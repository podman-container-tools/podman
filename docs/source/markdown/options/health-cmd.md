####> This option file is used in:
####>   podman podman-container.unit.5.md.in, create, run, update
####> If file is edited, make sure the changes
####> are applicable to all of those.
<< if is_quadlet >>
### `HealthCmd="command"` | `HealthCmd=["command", "arg1", ...]`
<< else >>
#### **--health-cmd**=*"command"* | *'["command", "arg1", ...]'*
<< endif >>

Set or alter a healthcheck command for a container. The command is a command to be executed inside the
container that determines the container health. The command is required for other healthcheck options
to be applied. A value of **none** disables existing healthchecks.

Multiple options can be passed in the form of a JSON array; otherwise, the command is interpreted
as an argument to **/bin/sh -c**.
Use the JSON array form when the image has no **/bin/sh**, for example a distroless image:
the string form cannot run there, so the container never becomes healthy.
An array with only one element is still run through **/bin/sh -c**; use `["CMD", "command"]` in that case.

Note: The default values are used even if healthcheck is configured in the image.
