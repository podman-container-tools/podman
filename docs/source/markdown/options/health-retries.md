####> This option file is used in:
####>   podman podman-container.unit.5.md.in, create, run, update
####> If file is edited, make sure the changes
####> are applicable to all of those.
<< if is_quadlet >>
### `HealthRetries=retries`
<< else >>
#### **--health-retries**=*retries*
<< endif >>

The number of retries allowed before a healthcheck is considered to be unhealthy. The default value is **3**. A value of **0** is rejected, except when a container is created without a healthcheck command: the value is then ignored, and a healthcheck from the image keeps its own number of retries.

Note: This parameter can overwrite the healthcheck configuration from the image.
