# Web dashboard

Watchtower can serve a small web dashboard. From it you can:

- see the containers Watchtower watches, and which of them have a newer image,
- check for updates, or update everything or a single container, on demand,
- add, test and remove **registry logins** (Docker Hub, GitHub Container Registry, Quay.io, GitLab or any other
  registry), without editing a `config.json` or recreating the container,
- follow recent runs and log messages, and review the configuration Watchtower was started with.

![The Watchtower dashboard](assets/dashboard.png)

The dashboard is part of the Watchtower binary: there is nothing else to install, and it loads nothing from the
internet.

## Enabling the dashboard

Set `WATCHTOWER_HTTP_API_UI=true`, choose a token with `WATCHTOWER_HTTP_API_TOKEN`, and publish port 8080. Mount a
volume at `/data` to keep the registry logins you add when the container is recreated:

```yaml
services:
  watchtower:
    image: shounak6942/watchtower
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - watchtower-data:/data
    environment:
      WATCHTOWER_HTTP_API_UI: "true"
      WATCHTOWER_HTTP_API_TOKEN: "a-long-random-token"
      WATCHTOWER_CLEANUP: "true"

volumes:
  watchtower-data:
```

Open `http://localhost:8080/` and sign in with the token. Generate a strong token with, for example,
`openssl rand -hex 32`. Like other secrets, the token can also be read from a file (see
[HTTP API Token](arguments.md#http_api_token)).

Unlike `--http-api-update`, the dashboard does not turn off scheduled runs: Watchtower keeps checking on its
`--interval` or `--schedule`, and the dashboard adds on-demand runs on top. Only one run happens at a time; while one
is in progress, the dashboard's buttons are disabled.

!!! warning "Keep the dashboard private"
    Anyone with the token can update your containers and read the registry usernames Watchtower uses. Do not
    publish the port to the internet. Bind it to `127.0.0.1` as above, or to a private network, and put it behind a
    reverse proxy with HTTPS if you open it from other machines. The dashboard works under a sub-path
    (for example `https://example.com/watchtower/`), as all of its links are relative.

## Checking and updating

- **Check for updates** pulls new images and reports which containers would change, but leaves every container
  as it is (like `--monitor-only`). Containers show *Update available* afterwards.
- **Update now** pulls new images and recreates the watched containers that have a newer image, exactly like a
  scheduled run.
- The **Update** button of a container runs an update for that container only. Containers with the monitor-only
  label get a **Check** button instead.

Runs started from the dashboard send notifications like any other run. The [Activity](#activity_and_logs) tab lists the
results.

## Registry logins

A login is needed to update images from private repositories, and raises the pull rate limit of Docker Hub. In
the **Registries** tab, choose the registry, enter the username and a password or access token, and select
**Save login**. Watchtower checks the login against the registry first, and only saves it if the registry accepts
it. **Test login** checks a login without saving it. For Docker Hub, the check also shows how many pulls the account
has left.

| Registry                  | Username             | Password                                                                    |
|---------------------------|----------------------|-----------------------------------------------------------------------------|
| Docker Hub                | Docker ID            | A [personal access token](https://docs.docker.com/security/for-developers/access-tokens/) with read-only access |
| GitHub Container Registry | GitHub username      | A personal access token (classic) with the `read:packages` scope           |
| Quay.io                   | Robot account name   | The robot account's token                                                   |
| GitLab                    | GitLab username      | An access token with the `read_registry` scope, or a deploy token           |
| Other registries          | As for `docker login`| As for `docker login`                                                       |

Logins are used from the next check, without a restart. For a registry with a login saved in the dashboard,
that login is used instead of `REPO_USER`/`REPO_PASS` and of the Docker config file. Registries without one keep
using those as before (see [Private registries](private-registries.md)).

Logins are saved in `/data/registries.json`, which only Watchtower can read (mode `0600`). Change the location
with [`WATCHTOWER_REGISTRY_CREDENTIALS_FILE`](arguments.md#registry_credentials_file). Like a Docker `config.json`,
the file holds the tokens in plain text: protect the volume accordingly, and prefer read-only access tokens to
account passwords. The dashboard never sends a saved password or token back to the browser.

## Activity and logs

The **Activity** tab lists the last 25 runs, scheduled or not, with the result for each container. The **Logs** tab
shows the last 500 log messages at info level and above. Both are kept in memory and start empty when Watchtower
restarts. Debug and trace messages are never shown, as they can include credentials.

## Endpoints

The dashboard uses these endpoints, which you can also call yourself. All of them require the token in an
`Authorization: Bearer <token>` header, and request bodies must be JSON.

| Method   | Path                         | Description                                                                                     |
|----------|------------------------------|-------------------------------------------------------------------------------------------------|
| `GET`    | `/v1/status`                 | Configuration, the run in progress, the next scheduled run and recent runs                      |
| `GET`    | `/v1/containers`             | Containers, whether they are watched, and their last result                                     |
| `POST`   | `/v1/runs`                   | Start a run in the background: `{"mode": "update" or "check", "containers": ["name"]}`. Answers 409 if a run is in progress |
| `GET`    | `/v1/logs?since=<seq>`       | Log messages after the given sequence number                                                    |
| `GET`    | `/v1/registries`             | Saved logins (without passwords) and the other credential sources                               |
| `POST`   | `/v1/registries`             | Save a login: `{"registry", "username", "password"}`. Add `"skipVerify": true` to skip the check |
| `POST`   | `/v1/registries/test`        | Check a login without saving it. Without a password, the saved one is checked                  |
| `DELETE` | `/v1/registries/{registry}`  | Remove a saved login                                                                            |

```bash
curl -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"registry": "docker.io", "username": "me", "password": "dckr_pat_..."}' \
  http://localhost:8080/v1/registries
```
