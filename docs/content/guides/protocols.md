---
title: "Other protocols"
description: "Call GraphQL, gRPC, WebSocket, SSE and MQTT endpoints from the terminal."
weight: 7
aliases: ["/protocols/", "/protocols/graphql/", "/protocols/grpc-and-websocket/"]
---

Saved requests are HTTP. For other protocols apigent has one-shot commands that take the endpoint as an argument. They are not saved or recorded, and only `mqtt` fills placeholders from environments.

## GraphQL

```bash
apigent graphql https://api.example.com/graphql --query '{ users { name email } }'

apigent graphql https://api.example.com/graphql \
  --query 'query($limit: Int!) { users(limit: $limit) { name } }' \
  --vars '{"limit": 10}'

apigent graphql https://api.example.com/graphql --query-file queries/get-users.graphql --op GetUsers
```

To keep a GraphQL call with auth and environments, save it as an ordinary POST request with a JSON body (`{"query": "...", "variables": {...}}`) and run it with `apigent run`. Flags: [`apigent graphql`]({{< relref "/cli/graphql" >}}).

## gRPC

```bash
apigent grpc localhost:50051 --list                                    # services via reflection
apigent grpc localhost:50051 --service UserService --method GetUser --data '{"id": 1}'
```

TLS options: `--cacert`, `--cert`, `--key`, `--server-name`, or `--insecure` for testing. Flags: [`apigent grpc`]({{< relref "/cli/grpc" >}}).

## WebSocket

```bash
apigent ws wss://echo.example.com --send '{"type":"ping"}'     # send one message and exit
apigent ws wss://echo.example.com --pretty --timestamp         # interactive (stdin/stdout)
apigent ws wss://echo.example.com --send ping --json           # {"ok":true,"type":"text","body":"ping"}
```

Flags: [`apigent ws`]({{< relref "/cli/ws" >}}).

## Server-Sent Events

```bash
apigent sse https://api.example.com/events --event order.created --json
```

Flags: [`apigent sse`]({{< relref "/cli/sse" >}}).

## MQTT

```bash
apigent mqtt pub 'mqtts://{{MQTT_HOST}}' -u '{{MQTT_USER}}' -P '{{MQTT_PASSWORD}}' \
  -t devices/42/cmd -m '{"op":"ping"}' --qos 1

apigent mqtt sub 'mqtts://{{MQTT_HOST}}' -u '{{MQTT_USER}}' -P '{{MQTT_PASSWORD}}' \
  -t 'devices/+/status' --count 1 --for 30s
```

The placeholders are filled from the active environment, or the one named with `--env`. Flags: [`apigent mqtt`]({{< relref "/cli/mqtt" >}}).
