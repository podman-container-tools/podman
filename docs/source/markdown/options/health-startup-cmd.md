####> This option file is used in:
####>   podman podman-container.unit.5.md.in, create, run, update
####> If file is edited, make sure the changes
####> are applicable to all of those.
<< if is_quadlet >>
### `HealthStartupCmd="command"` | `HealthStartupCmd=["command", "arg1", ...]`
<< else >>
#### **--health-startup-cmd**=*"command"* | *'["command", "arg1", ...]'*
<< endif >>

Set a startup healthcheck command for a container. This command is executed inside the container and is used to gate the regular
healthcheck. When the startup command succeeds, the regular healthcheck begins and the startup healthcheck ceases. Optionally,
if the command fails a set number of times, the container is restarted. A startup healthcheck can be used to ensure that
containers with an extended startup period are not marked as unhealthy until they are fully started. Startup healthchecks can only be
used when a regular healthcheck (from the container's image or the
<< '`HealthCmd=`' if is_quadlet else '`--health-cmd` ' >> option) is also set.
If << '`HealthCmd=`' if is_quadlet else '`--health-cmd` ' >> option was set, but the << '`HealthStartupCmd=`' if is_quadlet else '`--health-startup-cmd` ' >> option was not provided, then the value of the << '`HealthCmd=`' if is_quadlet else '`--health-cmd` ' >> option is used for startup health check.

A command with arguments can be passed in the form of a JSON array; otherwise, the command is interpreted
as an argument to **/bin/sh -c**.
Use the JSON array form when the image has no **/bin/sh**, for example a distroless image:
the string form cannot run there, so the startup healthcheck never succeeds.
An array with only one element is still run through **/bin/sh -c**; use `["CMD", "command"]` in that case.
