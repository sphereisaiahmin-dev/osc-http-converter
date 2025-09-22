# OSC to HTTP Converter for VLC

This project provides a small Go service that listens for OSC messages on your local
network and converts them into HTTP requests targeting a VLC media player instance.
It allows you to integrate lighting desks, digital audio workstations, or any other
OSC-capable device with VLC's web interface using a simple, declarative configuration file.

## Features

- Listens for OSC messages on UDP and maps them to HTTP requests.
- Configurable routes that translate OSC addresses and arguments into VLC commands.
- Supports templating of query parameters, request bodies, and headers using OSC
  message arguments (e.g. `{0}` resolves to the first OSC argument).
- Works with VLC's built-in HTTP interface, including optional basic authentication.
- Records structured logs whenever OSC commands are received and when HTTP
  requests succeed or fail, with configurable destinations (console, text file,
  or SQLite database).

## Prerequisites

1. Install [Go](https://go.dev/) 1.20 or newer.
2. Enable VLC's HTTP interface ("View > Add Interface > Web"), and ensure VLC is
   reachable from the machine running this bridge. Note the listening address,
   port (default `8080`), and optional password configured within VLC.

## Configuration

The service is configured via YAML. An example configuration is provided in
[`config.example.yaml`](config.example.yaml). Copy it to `config.yaml` and update the
connection details for your environment:

```bash
cp config.example.yaml config.yaml
```

Key configuration sections:

- `osc.listen_address`: UDP address the server listens on for OSC messages.
- `http.base_url`: Base URL of the VLC HTTP interface (e.g. `http://192.168.1.50:8080`).
- `http.username` / `http.password`: Credentials for VLC's HTTP basic authentication
  (VLC typically uses an empty username and the configured password).
- `logging.destination`: Where structured OSC/HTTP events should be written
  (`console`, `file`, or `database`). Additional destination-specific options are
  listed below.
- `routes`: A list of mappings from OSC addresses to HTTP requests. Each route can
  provide a `path`, `method` (defaults to GET), optional `query` parameters,
  request `body`, and HTTP `headers`. Values support placeholders like `{0}`, `{1}`,
  etc. that are replaced with OSC arguments at runtime.

### Example routes

The example configuration includes a few useful defaults:

| OSC Address       | Description                             | VLC Command                             |
| ----------------- | --------------------------------------- | --------------------------------------- |
| `/vlc/play`       | Resume playback                         | `command=pl_play`                       |
| `/vlc/pause`      | Toggle pause                            | `command=pl_pause`                      |
| `/vlc/stop`       | Stop playback                           | `command=pl_stop`                       |
| `/vlc/next`       | Advance to the next playlist item       | `command=pl_next`                       |
| `/vlc/volume`     | Set volume using OSC argument `{0}`     | `command=volume&val={0}`                |
| `/vlc/open`       | Enqueue a URL passed as OSC argument    | `command=in_enqueue&input={0}`          |

Feel free to add, remove, or modify routes to match your show's control scheme.

### Logging destinations

The bridge emits structured JSON logs for each OSC message and its resulting HTTP
request. Configure the destination under the `logging` section:

- `console`: writes each log entry to standard output (the default, ideal for
  prototyping or containerized deployments).
- `file`: appends JSON log entries to the file specified by `logging.file_path`,
  creating parent directories as needed. This is useful when you need to ship
  logs separately or archive them alongside show files.
- `database`: stores events in a SQLite database at `logging.database_path`, which
  the bridge creates on first use with a simple `osc_logs` table for later
  analysis.

## Running the bridge

Run the service from the repository root:

```bash
go run . -config config.yaml
```

The server will log the OSC address mappings and start listening for messages.
Send OSC commands (e.g. using `oscsend` or your preferred OSC controller) to the
configured `listen_address`, and the bridge will forward the corresponding HTTP
requests to VLC.

To run the bridge continuously, you can build a binary:

```bash
go build -o osc-http-converter
./osc-http-converter -config config.yaml
```

## Testing the OSC routes

You can test the setup locally by installing the `osc` tools package (e.g. `apt install
liblo-tools` on Debian/Ubuntu) and sending OSC messages:

```bash
# Pause or resume playback
oscsend localhost 9000 /vlc/pause

# Set the VLC volume to 320
oscsend localhost 9000 /vlc/volume i 320

# Enqueue a network stream
oscsend localhost 9000 /vlc/open s http://example.com/stream.mp3
```

Adjust the OSC message types (`i` for integers, `s` for strings, etc.) to match the
routes you defined in the configuration file.

## Extending the converter

Although the example configuration focuses on VLC, the bridge can forward OSC
messages to any HTTP endpoint. Simply add new routes to the configuration and point
`http.base_url` to the desired service.
