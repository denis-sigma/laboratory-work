#!/usr/bin/env python3
"""Reproduce the 32-client TripGo HTTP load check on the local lab stand."""

import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
from datetime import datetime, timezone
import http.client
import json
import math
import sys
import time
from typing import NamedTuple
import uuid


CLIENTS = 32
TRIPS_PER_CLIENT = 50
TRIP_INTERVAL_SECONDS = 0.32
TRIPS_PATH = "/api/v1/trips"
COORDINATES = {"latitude": 59.935, "longitude": 30.34}
OPERATIONS = ("create", "position", "finish")
HEADERS = {"Content-Type": "application/json"}
HOST = "127.0.0.1"


class Sample(NamedTuple):
    operation: str
    status: int | str
    duration_ms: float
    expected: bool


def post(connection, operation, path, body, expected_status):
    started_at = time.perf_counter()
    try:
        connection.request("POST", path, json.dumps(body) if body is not None else None, HEADERS)
        response = connection.getresponse()
        payload = response.read()
        status = response.status
    except (OSError, http.client.HTTPException):
        payload = b""
        status = "network_error"
    duration_ms = (time.perf_counter() - started_at) * 1000
    return Sample(operation, status, duration_ms, status == expected_status), payload


def run_trip(port, user_id):
    with closing(http.client.HTTPConnection(HOST, port, timeout=15)) as connection:
        create, payload = post(connection, "create", TRIPS_PATH, {
            "user_id": user_id,
            "driver_id": str(uuid.uuid4()),
            "start_point": COORDINATES,
            "end_point": {"latitude": 59.929, "longitude": 30.3626},
            "price": 1450,
        }, 201)
        if not create.expected:
            return [create]
        try:
            trip_id = uuid.UUID(json.loads(payload)["id"])
        except (KeyError, TypeError, ValueError, AttributeError):
            return [create._replace(expected=False)]

        path = f"{TRIPS_PATH}/{trip_id}"
        position, _ = post(connection, "position", f"{path}/positions", {
            "coordinates": COORDINATES,
            "recorded_at": datetime.now(timezone.utc).isoformat(),
        }, 201)
        finish, _ = post(connection, "finish", f"{path}/finish", None, 200)
        return [create, position, finish]


def run_client(index, port, user_id, start):
    trips = []
    for iteration in range(TRIPS_PER_CLIENT):
        due = start + (iteration + index / CLIENTS) * TRIP_INTERVAL_SECONDS
        time.sleep(max(0, due - time.perf_counter()))
        trips.append(run_trip(port, user_id))
    return trips


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, default=8080, help="Local TripGo HTTP port")
    port = parser.parse_args().port

    try:
        with closing(http.client.HTTPConnection(HOST, port, timeout=5)) as connection:
            connection.request("GET", "/ready")
            status = connection.getresponse().status
            if status != 200:
                raise RuntimeError(f"/ready returned HTTP {status}")
    except (OSError, http.client.HTTPException, RuntimeError) as error:
        print(f"TripGo is not ready at {HOST}:{port}: {error}", file=sys.stderr)
        return 1

    user_id = str(uuid.uuid4())
    start = time.perf_counter() + 0.1
    with ThreadPoolExecutor(max_workers=CLIENTS) as pool:
        futures = [
            pool.submit(run_client, index, port, user_id, start) for index in range(CLIENTS)
        ]
        trips = [trip for future in futures for trip in future.result()]
    seconds = time.perf_counter() - start

    samples = [sample for trip in trips for sample in trip]
    durations = sorted(sample.duration_ms for sample in samples)
    complete_trips = sum(len(trip) == len(OPERATIONS) and all(s.expected for s in trip)
                         for trip in trips)
    unexpected = sum(not sample.expected for sample in samples)
    planned_trips = CLIENTS * TRIPS_PER_CLIENT
    print(json.dumps({
        "clients": CLIENTS,
        "planned_trips": planned_trips,
        "complete_trips": complete_trips,
        "requests": len(samples),
        "statuses": dict(Counter(sample.status for sample in samples)),
        "unexpected": unexpected,
        "seconds": round(seconds, 2),
        "p95_ms": round(durations[math.ceil(0.95 * len(durations)) - 1], 2),
        "requests_per_second": round(len(samples) / seconds, 1),
        "per_operation": {
            operation: dict(Counter(sample.status for sample in samples
                                    if sample.operation == operation))
            for operation in OPERATIONS
        },
        "test_user_id": user_id,
    }, indent=2))
    return int(complete_trips != planned_trips or unexpected != 0)


if __name__ == "__main__":
    sys.exit(main())
