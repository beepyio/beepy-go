<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/beepyio/beepy-go/main/.github/assets/beepy-go-banner-dark.svg">
    <img alt="beepy. and the Go logo, then the command go get github.com/beepyio/beepy-go" src="https://raw.githubusercontent.com/beepyio/beepy-go/main/.github/assets/beepy-go-banner-light.svg" width="560">
  </picture>
</p>

<p align="center">
  <strong>Get a ping on your phone when your Go service needs you.</strong><br>
  Send posts and asks to yourself and your team in the Beepy mobile app.
</p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/beepyio/beepy-go"><img alt="go version" src="https://img.shields.io/github/v/tag/beepyio/beepy-go?label=go&color=264D83&style=flat-square&labelColor=13253D"></a>
  <a href="https://github.com/beepyio/beepy-go/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/beepyio/beepy-go/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="https://github.com/beepyio/beepy-go/blob/main/LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-545B65?style=flat-square&labelColor=13253D"></a>
</p>

<p align="center">
  <a href="https://docs.beepy.io/sdks/go">Docs</a> ·
  <a href="https://docs.beepy.io/api">API reference</a> ·
  <a href="https://app.beepy.io">Web dashboard</a> ·
  <a href="https://beepy.io/support">Support</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/beepyio/beepy-go/main/.github/assets/beepy-sdk-ask-story-dark.png">
    <img alt="An ask in Beepy: Ship v2.4.1 to production? Approve: approved by Dana Whitfield after 42s, the deploy runs. Deny: denied by Dana Whitfield after 1m 5s, nothing is deployed." src="https://raw.githubusercontent.com/beepyio/beepy-go/main/.github/assets/beepy-sdk-ask-story-light.png" width="584">
  </picture>
</p>

## Install

```sh
go get github.com/beepyio/beepy-go
```

You need Go 1.26 or newer and the **Beepy mobile app** on your phone ([App Store](https://apps.apple.com/app/beepy/id6846029689) · [Google Play](https://play.google.com/store/apps/details?id=io.beepy.app)). In a new folder, run `go mod init` with a name for your module first.

## API key

Make a key in the [web dashboard](https://app.beepy.io), in the channel's settings under **Credentials**. Keep it in the environment variable `BEEPY_API_KEY`, never in code. To send an ask and wait for its answer, the key needs the permissions `asks:write` and `own:read`.

```go
import beepy "github.com/beepyio/beepy-go"
```

```go
client, err := beepy.NewFromEnv()
```

## First post

```go
post, err := client.Posts.Create(ctx, &beepy.PostCreate{Title: "Deploy finished", Text: "api v2.4.1 is live"})
```

`ctx` is the `context.Context` of your program, such as `context.Background()`. The post reaches your Beepy workspace, not your own app's users. To reach your app's own users, with their consent, there is [Beepy Connect](https://docs.beepy.io/connect). A key for several channels and no default channel also needs `ChannelID`.

## Ask and wait for the answer

```go
result, err := client.Asks.CreateAndWait(ctx, &beepy.AskCreate{
	Title: "Ship v2.4.1 to production?", Kind: "deploy", ExpiresIn: 600,
	Questions: []beepy.AskQuestion{{Key: "confirm", Options: []beepy.AskOption{
		{Key: "approve", Label: "Approve", Recommended: true},
		{Key: "deny", Label: "Deny"},
	}}},
}, beepy.WithWaitTimeout(10*time.Minute))
if err == nil && result.Approved() { /* deploy */ }
```

Asks need a paid plan (Pro or higher).

`Approved()` is true only for **Approve**. Deny, no answer, an expired or canceled ask: all false. A stand-in's answer and a test key's answer count too: check `AnsweredAs` and `Source` in `result.Ask.Answer` when they must not. An idempotency key of your own belongs to one ask: a used one returns the old ask with its old answer.

### Show exactly what a yes starts

With `Details` the ask shows what will run, letter for letter, and where. `ApprovedFor` is true only for a yes to exactly that:

```go
options := []beepy.AskOption{{Key: "approve", Label: "Approve", Recommended: true}, {Key: "deny", Label: "Deny"}}
command, where := "./deploy.sh --env production", "api-prod · /srv/api"

result, err := client.Asks.CreateAndWait(ctx, &beepy.AskCreate{
	Title: "Deploy to production?", Kind: "deploy", ExpiresIn: 600,
	Questions: []beepy.AskQuestion{{Key: "confirm", Options: options}},
	Details: beepy.AskDetailsInput{
		Runs: command, RunsKind: "command", Where: where, Changes: "2 tables", Tied: true, HiddenParts: beepy.Ptr(0),
	},
})
if err == nil && result.ApprovedFor(command, where) { /* start exactly this command, once */ }
```

- **Compare with what you are about to start**, right before you start it, not with what the ask holds. When the command has changed since, ask again, with the ID of the old ask in `Details.Replaces`. The old ask then has `Changed`, and `ApprovedFor` is false for it.
- **Every doubt is a no:** an ask without `Details`, one more space, a `Where` that only one side names. An empty `where` means no place.
- **`Tied: true` is your promise** that you start only what `Runs` and `Where` show, once. Beepy cannot check it, and the SDK does not know whether a yes was used before.
- **Hide secrets yourself:** put `…` in the place of each and count them in `HiddenParts`, then compare with that same text. Never hide what a shell acts on. Beepy refuses the keys it recognizes, but no filter finds every secret.
- `Text` cannot be sent with `Details`: Beepy writes it, for apps that do not show the details yet.

When Beepy does not show exactly the `Details` you sent, for example an API that does not know them yet, `Create` and `CreateAndWait` cancel the ask and return a `*beepy.DetailsError` (code `details_not_shown`). Its `Ask` is the ask after the cancel; if that is still pending, the cancel failed and the ask may be open in Beepy.

## Report a run

Report a job's progress, from start to end. Like asks, runs need a paid plan (Pro or higher). Use the run's ID, as here: a key for several channels cannot use the `RunKey` in its place.

```go
run, err := client.Runs.Start(ctx, &beepy.RunStart{RunKey: "backup:2026-12-22", Title: "Nightly backup", StepCount: 3})
if err != nil {
	return err
}
err = client.Runs.Update(ctx, run.ID, &beepy.RunUpdate{StepIndex: 2, StepLabel: "Upload"})
run, err = client.Runs.End(ctx, run.ID, &beepy.RunEnd{Result: beepy.RunResultSucceeded})
```

## Check a webhook signature

Beepy signs every webhook event. Check the raw body before you parse it. An event can arrive more than once: skip a `webhook-id` you have already handled. In an HTTP handler, `rawBody` is what `io.ReadAll(r.Body)` returns.

```go
wh, err := beepy.NewWebhook(os.Getenv("BEEPY_WEBHOOK_SECRET"))
event, err := wh.Verify(rawBody, r.Header)  // err is a *beepy.WebhookError
```

## Errors and retries

Calls are tried up to 3 times with the same idempotency key when another try can help. A quota and other `4xx` errors come back at once. When the API sends no response, as after a timeout, the error is a `*beepy.NetworkError`.

```go
post, err := client.Posts.Create(ctx, &beepy.PostCreate{Title: "Deploy finished"})
var apiErr *beepy.APIError
if errors.As(err, &apiErr) && apiErr.Code == "validation_failed" && apiErr.Problem != nil {
	fmt.Println(apiErr.Problem.Errors)
}
```

## Test your code

Test your code with no network, no API key and no real wait. Give it `fake.Client` and say what the person answers.

```go
import "github.com/beepyio/beepy-go/beepytest"

func deploy(ctx context.Context, client *beepy.Client, version string) bool {
	options := []beepy.AskOption{{Key: "approve", Label: "Approve"}, {Key: "deny", Label: "Deny"}}
	ask := &beepy.AskCreate{Title: "Ship " + version + "?", Questions: []beepy.AskQuestion{{Key: "confirm", Options: options}}}
	result, err := client.Asks.CreateAndWait(ctx, ask)
	return err == nil && result.Approved()
}

func TestApproved(t *testing.T) {
	fake := beepytest.New(t)
	fake.Approve()
	if !deploy(t.Context(), fake.Client, "v2.4.1") || fake.SentAsks()[0].Title != "Ship v2.4.1?" {
		t.Errorf("not deployed, or another ask: %+v", fake.SentAsks())
	}
}

func TestDenied(t *testing.T) {
	fake := beepytest.New(t)
	fake.Deny()
	if deploy(t.Context(), fake.Client, "v2.4.1") {
		t.Error("deployed without approval")
	}
}
```

An ask without an answer in the script fails the test. A line of the script that no ask took is not reported, so check `fake.SentAsks()` too. There are also `Expire()`, `NoAnswer()`, `Fail(status, code)` and `NoNetwork()`.

To try the real API, use a test key (`bpy_test_…`) with `TestOutcome`.

## Versions and support

Go 1.26 and 1.27. An old version is dropped only in a minor release. While the version starts with 0, a minor release may also change a name; the changelog says when.

- **Docs:** [Go](https://docs.beepy.io/sdks/go) · [API reference](https://docs.beepy.io/api) · [Webhooks](https://docs.beepy.io/api/webhooks)
- **Help:** [Beepy support](https://beepy.io/support) for your account or delivery; [issues](https://github.com/beepyio/beepy-go/issues) for a bug in this SDK.
- **Security:** report problems privately, as [`SECURITY.md`](https://github.com/beepyio/beepy-go/blob/main/SECURITY.md) describes.
- **Privacy and terms:** [Privacy Policy](https://beepy.io/privacy) · [Terms of Service](https://beepy.io/terms)
- **License:** [MIT](https://github.com/beepyio/beepy-go/blob/main/LICENSE). The Beepy name and logos are trademarks of Joystery Ltd and are not covered by it. The Go logo is a trademark of Google. Beepy is not affiliated with Google.
