# Roadmap

[← Argos](../README.md)

Version 0.1 observes, warns, verifies commits and answers agents before they act. The next steps depend on what its episodes show.

## Next

- **State in Postgres**, for cron in containers without a volume.
- **Jobs that wait too long** to start, not only those that run too long.
- **Expired leases** in job tables, a surer sign of a dead worker than the duration.
- **Database behind the code**, read from the readiness address of the service.
- **More rules for `verify`:** versioned files that depend on ignored ones.
- **A sandbox of the system** under the guard, for what reading a command cannot see.
- **More agents** for `argos connect`: Pi, Ciel and Codex.
- **A Prometheus or custom SQL check**, for what is specific to a project.

## Acting, only with permission

Two questions decide what Argos may do, and only the first can be learned:

1. **Will the space come back?** Episodes answer it.
2. **Can this be lost?** Only you can say.

| Action | Condition |
|---|---|
| Warn | Always |
| Freeze a program that will not fit | Learned from its episodes, once enabled |
| End a program or restart a service | Only what the configuration names |

Acting will come with a simulation mode that records what it would have done, and it will never touch the graphical session, `systemd`, package managers or databases by default.

## Not planned

- A language model deciding during an emergency or allowing an action. Whether something fits is a subtraction.
- Dashboards and long-term metrics. Prometheus and Grafana do that.
