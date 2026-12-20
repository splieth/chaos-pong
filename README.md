# chaos-pong

> A classic Pong game with a twist: miss the ball and it wreaks havoc on your cloud infrastructure.

![The left player just missed the ball and lost a volume](docs/screenshot.png)

## Motivation

Chaos engineering is the practice of deliberately introducing failures into systems to build confidence in their resilience. Tools like Netflix's Chaos Monkey have shown that randomly terminating infrastructure can expose weaknesses before they cause real outages.

But chaos engineering can feel abstract and low-stakes when it's just a cron job running in the background. Chaos Pong makes it personal. Every missed ball destroys something, and your Pong skills decide whether your infrastructure survives.

By default that infrastructure is made up, so you can play without a cloud account. If you are brave enough, point it at AWS or GCP.

## What Works

- Two players on one keyboard, or over the network
- Every missed ball triggers a random chaos action in the background
- A made-up infrastructure to destroy, separate for each player or shared
- A panel with the health of the infrastructure and the latest hits
- Losing the match when your infrastructure is gone, with a damage report and a rematch
- Classic rules for a match to 11 points
- Levels: the longer the match, the faster the ball and the more chaos per miss
- Prometheus metrics and a Grafana dashboard for a second screen
- Terminating EC2 instances and deleting EBS volumes on AWS, as a dry run or for real
- Deleting Compute Engine instances on GCP, as a dry run or for real

Nobody has pointed the cloud providers at a real account yet, see [Cloud Providers](#cloud-providers).

## What Is Planned

Power-ups, sounds and more, see the [milestones](https://github.com/splieth/chaos-pong/milestones).

## Prerequisites

- Go 1.26+
- AWS or GCP credentials, only for `dry-run` and `live`
- Docker, only for `make test-moto` and `make dashboard`

## Getting Started

```bash
# Build and run the game
make run

# Run tests
make test

# Test the AWS provider against a simulated AWS
make test-moto
```

## Controls

| Key    | Action              |
|--------|---------------------|
| W / S  | Move left paddle    |
| Up / Down | Move right paddle |
| Space  | Rematch, once the match is over |
| Escape | Quit                |

## Winning and Losing

By default you lose when your infrastructure is gone. The match ends with the hit that destroys your last resource. On a shared stage it ends when the stage is down, and whoever destroyed more of it loses. With a [`limit`](#chaos-configuration), the match also ends once the limit is reached. Then the player who lost the bigger share of their infrastructure loses, or on a shared stage the one who destroyed more. A tie goes against the player whose miss came last.

The match stands still once it is decided and shows the winner with a damage report: points, destroyed resources by kind and failed chaos for both players. Misses from just before the end may still hit something and show up in the report. Press Space for a rematch, which starts a new match with all resources back.

To play classic Pong instead, start with `-rules classic`. Then the first to 11 points wins, and the chaos goes on but doesn't decide anything.

```bash
make run ARGS="-rules classic"
```

The number of resources sets the length of a match. With the `mock` provider you can choose it, see [Mock Provider](#mock-provider). The cloud providers use whatever you have tagged.

If nobody knows how many resources there are, for example with a mock that has none at all, the match never ends under the default rules.

## Levels

Every 4 points the match goes up a level, until level 3. At each level the serve gets faster and every paddle hit speeds the ball up a bit more. Every miss also runs one more chaos action, so a miss at level 3 hits three times. The level before the point counts. The scoreboard shows the level once it has gone up, and a rematch starts at level 1 again.

If an action fails, the rest of that miss is skipped. Levels never change the mode or the `limit`, so a higher level never turns a dry run into a live one.

```bash
make run ARGS="-levels 5 -level-points 2"   # up to level 5, one level every 2 points
make run ARGS="-levels 1"                   # no levels
```

## Multiplayer

One computer runs the server, both players start a client:

```bash
make server
make client ARGS="-server 192.168.1.23:4321"
```

Without `-server`, the client looks for a server on the same computer. The first player gets the left side, the second one the right side. Both can use W / S or the arrow keys. A rematch starts once both have pressed Space. If somebody leaves, the other one keeps their side and waits for the next player. Then a new match starts.

The server runs the game and the chaos. It reads `chaos.yaml` and takes `-config`, `-live`, `-rules`, `-levels` and `-level-points` like the local game. The clients don't need a config or any credentials. A client only works with a server of the same version.

| Server flag | Default | |
|---|---|---|
| `-addr` | `:4321` | Address to listen on |
| `-tick-rate` | `60` | Updates per second, has to divide 60. Lower values save bandwidth and add some delay, the game speed stays the same. |
| `-rules` | `infrastructure` | `classic` to play to 11 points, see [Winning and Losing](#winning-and-losing) |
| `-levels` | `3` | Highest level, `1` turns levels off, see [Levels](#levels) |
| `-level-points` | `4` | Points per level |
| `-metrics-addr` | off | Address for Prometheus, see [Metrics](#metrics) |

There is no password and no encryption. Anybody who can reach the server can join and miss balls on purpose, so keep it in your own network, above all in live mode.

## Chaos Configuration

The game reads `chaos.yaml` from the current directory. Without that file it starts in simulation mode. To use another file:

```bash
make run ARGS="-config my-chaos.yaml"
```

| Setting | Values | Default |
|---|---|---|
| `mode` | `simulation`, `dry-run`, `live` | `simulation` |
| `infrastructure` | `separate` (each player has their own resources), `shared` (both hit the same ones) | `separate` |
| `timeout` | Maximum time for one action, for example `10s` | `10s` |
| `limit` | Maximum number of resources a match destroys, `0` for no limit | `0` |
| `providers` | Providers with their options and actions | `mock` |

[`chaos.yaml`](chaos.yaml) has an example for every provider. The game checks the config on startup and won't start if something is wrong with it. That includes options it doesn't know, so a typo can't go unnoticed.

### Modes

| Mode | Providers | What happens |
|---|---|---|
| `simulation` | simulated only | Never calls a cloud API |
| `dry-run` | AWS, GCP | Asks the cloud whether the action would work, destroys nothing |
| `live` | AWS, GCP | Destroys real resources |

The active mode is shown at the top of the chaos panel next to the field.

### What Happens on a Miss

Every missed ball runs a random action against the infrastructure of the player who missed it, one more for every [level](#levels) above 1. This happens in the background, so the game keeps going while the cloud is busy. When something breaks, that side of the field lights up, or the whole field on a shared stage.

The chaos panel shows the health of each player and the latest hits. On a shared stage there is one health bar and a count of who hit how much. The health is the share of resources that are left from the start of the match. In a dry run, every resource that would have been destroyed counts as gone, so you can lose a match without losing anything real.

With a `limit`, the match stops destroying things once it has hit that many resources. Under the default rules that ends the match, see [Winning and Losing](#winning-and-losing). Under classic rules, later misses are logged as failed. A failed action counts too if it got as far as picking a resource, because after a timeout nobody knows whether that resource survived.

Every hit also goes to the log, see [Logging](#logging).

If the cloud is so slow that 16 misses are already waiting, further ones are dropped and logged as failed. Quitting the game with Escape, Ctrl-C or the window's close button cancels whatever is still running. In live mode, a cancelled action may still have gone through.

### Mock Provider

The `mock` provider makes up its own infrastructure, so you can play without a cloud account. It is on by default in simulation mode. If you list it in the config, it needs `enabled: true` like any other provider.

| Option | Default | Destroyed by |
|---|---|---|
| `instances` | 5 | `instance-terminate` |
| `volumes` | 3 | `volume-destroy` |
| `databases` | 2 | `database-drop` |

With `infrastructure: separate` every player gets this many, with `shared` they split them. Whatever is gone stays gone until the next match.

### Cloud Providers

The cloud providers have passed their tests against a simulated AWS ([moto](https://github.com/getmoto/moto)) and a fake of the GCP API. Nobody has tried them against a real account yet, so start with `dry-run`.

They only touch resources that you have tagged for it. On GCP the tags are labels.

| Tag | Value | |
|---|---|---|
| `chaos-engine` | `true` | Makes a resource fair game |
| `chaos-engine-player` | `left` or `right` | Says whose it is with `infrastructure: separate` |

With `infrastructure: shared`, everything tagged `chaos-engine=true` is on the stage and the player tag is ignored. So the same resources work for both settings.

On startup, and again for every multiplayer match, the game looks up the tagged resources. It won't start if the credentials don't work or a player has nothing to lose. What it finds there is 100% health.

### AWS

| Option | |
|---|---|
| `region` | Required |
| `profile` | A profile from your AWS config. It has to exist. Without it, the SDK looks for credentials in the usual places, like the environment. |

| Action | What it does |
|---|---|
| `ec2-instance-terminate` | Terminates a running instance |
| `ebs-destroy` | Detaches a volume by force, waits for it and deletes it |

- EBS volumes need the tags themselves. Tagging the instance is not enough.
- Terminating a tagged instance still deletes volumes that are set to "delete on termination", tagged or not.
- A detach can take longer than the default `timeout` of 10 seconds. Give `ebs-destroy` a minute. If it runs out of time, the volume stays on the stage and a later miss finishes the job.
- AWS won't detach the root volume of a running instance, so tag data volumes.

The credentials need these permissions:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["ec2:DescribeInstances", "ec2:DescribeVolumes", "ec2:DetachVolume"],
      "Resource": "*"
    },
    {
      "Effect": "Allow",
      "Action": ["ec2:TerminateInstances", "ec2:DeleteVolume"],
      "Resource": "*",
      "Condition": {"StringEquals": {"aws:ResourceTag/chaos-engine": "true"}}
    }
  ]
}
```

The condition keeps the credentials away from untagged resources, whatever the game does. `ec2:DetachVolume` has none because AWS also checks it against the instance, which may be untagged.

A dry run sends the same requests with the `DryRun` flag. AWS then checks the permissions and changes nothing.

### GCP

| Option | |
|---|---|
| `project` | Required |
| `zone` | Required, for example `europe-west1-b` |

| Action | What it does |
|---|---|
| `instance-terminate` | Deletes a running instance |

The provider uses [Application Default Credentials](https://cloud.google.com/docs/authentication/application-default-credentials), so `gcloud auth application-default login` or `GOOGLE_APPLICATION_CREDENTIALS` will do. They need the permissions `compute.instances.list` and `compute.instances.delete`.

GCP has no dry run. In `dry-run` mode the provider picks an instance and asks GCP whether the credentials may delete it.

### Safety

Live mode deletes things for good. Use an account where that is fine.

- `mode: live` only works together with the `-live` flag. Every enabled provider has to list its actions, and the config needs a `limit`.
- Cloud providers only touch resources tagged `chaos-engine=true`, see [Cloud Providers](#cloud-providers).
- Give the credentials no more than the permissions listed above.
- Try `dry-run` with the same config first.

### Using the Engine in Another Game

The `chaos` package doesn't know anything about Pong. Create an engine with the names of your players, as many as you like, and send it an event when one of them messes up:

```go
engine, err := chaos.NewEngine(ctx, cfg, "mario", "luigi", "peach")
defer engine.Close()

result := engine.Trigger(ctx, chaos.Event{ID: "banana-17", Player: "luigi"})
status, err := engine.Status(ctx)
```

Every event needs its own ID. If you send the same one twice, you get the first result again and nothing else breaks. Import the providers you want, for example `_ "github.com/splieth/chaos-pong/chaos/aws"`.

The engine logs every event with `log/slog`. Set `cfg.Logger` to give it your own logger, otherwise it uses `slog.Default()`.

### Adding a Provider

A provider implements two interfaces from the `chaos` package:

```go
type Provider interface {
    Info() Info
    Check(cfg ProviderConfig) error
    Open(ctx context.Context, env Env, cfg ProviderConfig) (Stage, error)
}

type Stage interface {
    Actions() []string
    Execute(ctx context.Context, action string) Result
    Total() int
    Remaining(ctx context.Context) (int, error)
    Close() error
}
```

`Info` lists the actions and options of the provider and says whether it is simulated. The engine uses it to check the config. `Check` is for what the names alone can't tell, like an option that has to be a number.

`Open` gets the provider's config and a `chaos.Env`, once for every player or once for the shared stage. `Env.Player` names the player whose infrastructure the stage may hit. It is empty on a shared stage. `Env.Tags()` returns the tags a resource needs for that. With `Env.DryRun` set, the stage must not change anything.

`Execute` returns a target, a success flag and a message. The engine adds the provider, action name, duration and timestamp. Leave the target empty only if nothing was touched, because the engine then tries another action. Return errors as a failed result so a broken action can't end the game.

`Total` is the number of resources at the start of the match and `Remaining` counts what is left. The engine uses both for the health of each player. It calls `Close` when the match is over.

Create a sub-package under `chaos/`, call `chaos.RegisterProvider()` from its `init()` and import the package in `chaos/providers`. Apart from the stage, a provider only takes and returns plain data, so it can move out of this repo and run as a plugin one day.

The package `chaos/chaostest` has the tests every provider has to pass. A cloud provider runs them against a fake of its API.

## Metrics

The game and the server serve Prometheus metrics if you give them an address. The client has none, it only shows what the server plays.

```bash
make server ARGS="-metrics-addr :9321"
curl localhost:9321/metrics
```

| Metric | Type | Labels | |
|---|---|---|---|
| `chaos_pong_matches_started_total` | counter | | Matches that have started |
| `chaos_pong_matches_running` | gauge | | Matches that are being played |
| `chaos_pong_players_connected` | gauge | | Players connected, server only |
| `chaos_pong_points_total` | counter | `player` | Points scored |
| `chaos_pong_score` | gauge | `player` | Score of the latest match |
| `chaos_pong_ball_speed` | gauge | | Field units per second, 0 without a match |
| `chaos_pong_level` | gauge | | Level of the match, 0 without a match |
| `chaos_pong_chaos_info` | gauge | `mode`, `infrastructure` | Always 1, the labels describe the chaos |
| `chaos_pong_chaos_actions_total` | counter | `provider`, `action`, `player`, `result` | Chaos actions |
| `chaos_pong_chaos_action_duration_seconds` | histogram | `provider`, `action` | How long the actions took |
| `chaos_pong_chaos_rejected_total` | counter | `player` | Misses that never reached an action |
| `chaos_pong_resources_initial` | gauge | `player` | Resources at the start of the match |
| `chaos_pong_resources_remaining` | gauge | `player` | Resources that are left |
| `chaos_pong_health_ratio` | gauge | `player` | Share of the resources that is left, 0 to 1 |

`player` is `left` or `right`. `result` is `success`, `failure` or `repeated`. A repeated action hit a resource that an earlier one had already destroyed, so it does no new damage. A miss gets rejected when the match has reached its `limit` or when too much chaos is waiting already.

The score and the resources keep their last values after a match and start over with the next one. If the engine can't count the resources, their metrics disappear until it can again. In a dry run, the remaining resources and the health drop as if the actions had been real, like in the game.

The endpoint has no password. `:9321` is open to your whole network, `127.0.0.1:9321` only to your own computer.

### Dashboard

![Grafana during a match in simulation mode](docs/dashboard.png)

`make dashboard` starts Prometheus and Grafana in Docker and `make dashboard-down` stops them. Prometheus scrapes the game on port 9321 of your computer every second, so start the game or the server with `-metrics-addr :9321`. With Docker Desktop, `127.0.0.1:9321` works too. The dashboard is the start page of <http://localhost:3000> and needs no login. To change it, log in as `admin` with the password `admin`. Both ports only listen on localhost.

The setup lives in [`monitoring/`](monitoring). To use your own Grafana, import [`monitoring/grafana/chaos-pong.json`](monitoring/grafana/chaos-pong.json). It expects a Prometheus data source with the UID `prometheus`.

## Logging

The game, the server and the client log to the terminal. All three take the same flags:

| Flag | Default | |
|---|---|---|
| `-log-level` | `info` | `debug`, `info`, `warn` or `error` |
| `-log-format` | `text` | `text` or `json` |

Every chaos event gets one line. If it failed, the line is a warning:

```
time=2026-12-19T04:49:04.219+01:00 level=INFO msg=chaos match=74d2f768 mode=simulation event=miss-1 player=right provider=mock action=database-drop target=db-0b4dbb029bd542edf success=true message="Dropped database" duration=3.125µs
```

At a higher level, the second action of the third miss is `miss-3-2`, and so on.

When a match is decided, a `match won` line names the winner and the reason.

The server gives every match and every connection an ID. Lines about a match have a `match` field, lines about a player a `conn` field, and `match started` says which connections play against each other. The local game has only one match, so it leaves the ID out.

With `-log-level debug` you also see how many resources each provider found at the start and which actions had nothing left to hit.

The config is logged once at startup. A provider may take a secret as an option, so the log only names the options that are set and leaves out their values. An error can still quote a value that is wrong, like a count that isn't a number.

## License

MIT
