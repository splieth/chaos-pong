# chaos-pong

> A classic Pong game with a twist: miss the ball and it wreaks havoc on your cloud infrastructure.

![The left player just missed the ball and lost a volume](docs/screenshot.png)

## Motivation

Chaos engineering is the practice of deliberately introducing failures into systems to build confidence in their resilience. Tools like Netflix's Chaos Monkey have shown that randomly terminating infrastructure can expose weaknesses before they cause real outages.

But chaos engineering can feel abstract and low-stakes when it's just a cron job running in the background. Chaos Pong makes it personal. Every missed ball destroys something, and your Pong skills decide whether your infrastructure survives.

By default that infrastructure is made up, so you can play without a cloud account. If you are brave enough, point it at AWS.

## What Works

- Two players on one keyboard, or over the network
- Every missed ball triggers a random chaos action in the background
- A made-up infrastructure to destroy, separate for each player or shared
- A panel with the health of the infrastructure and the latest hits
- Terminating EC2 instances and deleting EBS volumes on AWS, as a dry run or for real. This is experimental, see [AWS](#aws).

## What Is Planned

- GCP, and an AWS provider you can rely on ([#44](https://github.com/splieth/chaos-pong/issues/44))
- Losing the match when your infrastructure is gone ([#47](https://github.com/splieth/chaos-pong/issues/47))
- Power-ups, sounds and more, see the [milestones](https://github.com/splieth/chaos-pong/milestones)

## Prerequisites

- Go 1.25+
- AWS credentials, only for `dry-run` and `live`

## Getting Started

```bash
# Build and run the game
make run

# Run tests
make test
```

## Controls

| Key    | Action              |
|--------|---------------------|
| W / S  | Move left paddle    |
| Up / Down | Move right paddle |
| Escape | Quit                |

## Multiplayer

One computer runs the server, both players start a client:

```bash
make server
make client ARGS="-server 192.168.1.23:4321"
```

Without `-server`, the client looks for a server on the same computer. The first player gets the left side, the second one the right side. Both can use W / S or the arrow keys. If somebody leaves, the other one keeps their side and waits for the next player. Then a new match starts.

The server runs the game and the chaos. It reads `chaos.yaml` and takes `-config` and `-live` like the local game. The clients don't need a config or any credentials.

| Server flag | Default | |
|---|---|---|
| `-addr` | `:4321` | Address to listen on |
| `-tick-rate` | `60` | Updates per second, has to divide 60. Lower values save bandwidth and add some delay, the game speed stays the same. |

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
| `providers` | Providers with their options and actions | `mock` |

[`chaos.yaml`](chaos.yaml) has an example for every provider. The game checks the config on startup and won't start if something is wrong with it.

### Modes

| Mode | Providers | What happens |
|---|---|---|
| `simulation` | simulated only | Never calls a cloud API |
| `dry-run` | AWS | Asks the cloud whether the action would work, destroys nothing |
| `live` | AWS | Destroys real resources |

The active mode is shown at the top of the chaos panel next to the field.

GCP is only a placeholder. You can enable it, but every action fails.

### What Happens on a Miss

Every missed ball runs one random action against the infrastructure of the player who missed it. This happens in the background, so the game keeps going while the cloud is busy. When something breaks, that side of the field lights up, or the whole field on a shared stage.

The chaos panel shows the health of each player and the latest hits. On a shared stage there is one health bar and a count of who hit how much. Without the mock provider, the health is unknown.

Everything also goes to the terminal:

```
left missed: Terminated instance i-083539d437c144fed
right missed: Dropped database db-034f9380d341da00f
```

If the cloud is so slow that 16 misses are already waiting, further ones are dropped and logged as failed. Quitting the game with Escape, Ctrl-C or the window's close button cancels whatever is still running. In live mode, a cancelled action may still have gone through.

### Mock Provider

The `mock` provider makes up its own infrastructure, so you can play without a cloud account. It is on by default in simulation mode. If you list it in the config, it needs `enabled: true` like any other provider.

| Option | Default | Destroyed by |
|---|---|---|
| `instances` | 5 | `instance-terminate` |
| `volumes` | 3 | `volume-destroy` |
| `databases` | 2 | `database-drop` |

With `infrastructure: separate` every player gets this many, with `shared` they split them. Whatever is gone stays gone until the next match.

### AWS

| Action | What it does |
|---|---|
| `ec2-instance-terminate` | Terminates a running instance |
| `ebs-destroy` | Detaches a volume by force and deletes it |

The provider has only been tried against a simulated AWS, never against a real account. Known problems ([#44](https://github.com/splieth/chaos-pong/issues/44)):

- `ebs-destroy` doesn't wait until the volume is detached. Deleting it can fail, which leaves you with a detached volume.
- It can't count its resources, so the panel shows no health.
- Nothing limits how much a match can destroy. Every miss costs another resource until no tagged ones are left.

### Safety

Live mode deletes things for good. Use an account where that is fine.

- `mode: live` only works together with the `-live` flag, and every enabled provider has to list its actions.
- AWS actions only touch resources with the tag `chaos-engine`. Its value is the player, so `left` or `right`, for separate infrastructure and `shared` for a shared stage.
- EBS volumes need the tag themselves. Tagging the instance is not enough. Terminating a tagged instance still deletes volumes that are set to "delete on termination", tagged or not.
- Try `dry-run` with the same config first.

### Using the Engine in Another Game

The `chaos` package doesn't know anything about Pong. Create an engine with the names of your players, as many as you like, and send it an event when one of them messes up:

```go
engine, err := chaos.NewEngine(cfg, "mario", "luigi", "peach")

result := engine.Trigger(ctx, chaos.Event{ID: "banana-17", Player: "luigi"})
status, err := engine.Status(ctx)
```

Every event needs its own ID. If you send the same one twice, you get the first result again and nothing else breaks. Import the providers you want, for example `_ "github.com/splieth/chaos-pong/chaos/aws"`.

### Adding a Provider

Create a sub-package under `chaos/`, call `chaos.RegisterProvider()` from its `init()` and import the package in `chaos/providers`. A `chaos.Provider` lists its action names, says whether it is simulated, and has a `New` function that returns a `chaos.Stage` with the actions:

```go
type Action interface {
    Name() string
    Execute(ctx context.Context) Result
}
```

`New` gets the provider's config and a `chaos.Env`. `Env.Scope` names the infrastructure the actions may hit: the name of a player, or `shared`. With `Env.DryRun` set, they must not change anything.

`Execute` returns a target, a success flag and a message. The engine adds the provider, action name, duration and timestamp. Leave the target empty only if nothing was touched, because the engine then tries another action. Return errors as a failed result so a broken action can't end the game.

A stage can also count its resources. The engine uses that for the health of each player.

## License

MIT
