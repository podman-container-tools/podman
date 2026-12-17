% podman-farm-remove 1

## NAME
podman\-farm\-remove - Delete one or more farms

## SYNOPSIS
**podman farm remove** [*options*] *name*

**podman farm rm** [*options*] *name*

## DESCRIPTION
Delete one or more farms.

If the default farm is removed, one of the remaining farms is chosen at random as the new default farm.

## OPTIONS

#### **--all**, **-a**

Remove all farms.

#### **--ignore**, **-i**

Ignore errors when a specified farm does not exist, and exit successfully.

## EXAMPLE

Remove specified farm:
```
$ podman farm remove farm1
```
Remove a farm, ignoring the error if it does not exist:
```
$ podman farm rm --ignore farm1
```
Remove all farms:
```
$ podman farm rm --all
```

## SEE ALSO
**[podman(1)](podman.1.md)**, **[podman-farm(1)](podman-farm.1.md)**
