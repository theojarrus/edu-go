"""Local cross-check of POST /analyze at a nominal 500 requests/s."""
import time
from locust import HttpUser, constant_throughput, task

class MetricsUser(HttpUser):
    wait_time = constant_throughput(10)

    @task
    def analyze(self):
        stamp = time.time_ns() // 1_000_000
        metric = {"timestamp": stamp, "cpu": 35, "rps": 490 + stamp % 21}
        with self.client.post("/analyze", json=metric, headers={"Host": "streamgo.local"},
                              catch_response=True, timeout=3) as res:
            if res.status_code != 200:
                res.failure(f"HTTP {res.status_code}")
            elif "forecast" not in res.json():
                res.failure("missing forecast")
