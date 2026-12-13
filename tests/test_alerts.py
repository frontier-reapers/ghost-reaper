import json
import sys
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / ".agents" / "skills" / "combat" / "scripts"))
sys.path.insert(0, str(ROOT / ".agents" / "skills" / "pilot" / "scripts"))

import alerts as alerts_cli  # noqa: E402
import defend  # noqa: E402


class DefendUnitTests(unittest.TestCase):
    def test_weapon_detection_excludes_cutting_laser(self):
        mods = {
            "ship_powered": True,
            "modules": [
                {"module_id": 1, "type_name": "Cutting Laser", "online": True, "charge_quantity": 1},
                {"module_id": 2, "type_name": "Needle", "online": False, "charge_quantity": 1},
            ],
        }
        self.assertEqual(defend.find_online_weapons(mods), [])
        mods["modules"][1]["online"] = True
        weapons = defend.find_online_weapons(mods)
        self.assertEqual(len(weapons), 1)
        self.assertEqual(weapons[0]["type_name"], "Needle")

    def test_choose_defend_mode_guardrails(self):
        needle = [{"module_id": 2, "type_name": "Needle", "online": True}]
        healthy_vitals = {"hull_hp": 2100.0, "hull_damage": 100.0}
        cool_temp = {"internal": 250.0, "overheat_at": 500.0}
        one_mycena = [{"ball_id": "10", "type_name": "Mycena", "attacking_me": True, "distance": 4000.0}]

        mode, _ = defend.choose_defend_mode(
            "auto", weapons=needle, vitals=healthy_vitals, temperature=cool_temp, ships=one_mycena
        )
        self.assertEqual(mode, "fight")

        mode_unarmed, reason = defend.choose_defend_mode(
            "auto", weapons=[], vitals=healthy_vitals, temperature=cool_temp, ships=one_mycena
        )
        self.assertEqual(mode_unarmed, "evade")
        self.assertEqual(reason, "unarmed")

        mode_hot, _ = defend.choose_defend_mode(
            "auto", weapons=needle, vitals=healthy_vitals, temperature={"internal": 510.0, "overheat_at": 500.0}, ships=one_mycena
        )
        self.assertEqual(mode_hot, "evade")

        two_armillas = [
            {"ball_id": "11", "type_name": "Armilla", "attacking_me": True},
            {"ball_id": "12", "type_name": "Armilla", "targeting_me": True},
        ]
        mode_pack, _ = defend.choose_defend_mode(
            "auto", weapons=needle, vitals=healthy_vitals, temperature=cool_temp, ships=two_armillas
        )
        self.assertEqual(mode_pack, "evade")


class AlertsCLITests(unittest.TestCase):
    def test_alerts_cli_roundtrip(self):
        captured = []

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, format, *args):
                return

            def do_GET(self):
                captured.append(("GET", self.path, None))
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(
                    json.dumps(
                        {
                            "character_id": "101",
                            "character_name": "Pilot01",
                            "highest_tier": "red",
                            "auto_steer": True,
                            "armed": True,
                            "alerts": [{"hazard": "combat", "tier": "red", "title": "Under Fire", "detail": "atk=1"}],
                        }
                    ).encode("utf-8")
                )

            def do_POST(self):
                length = int(self.headers.get("Content-Length", "0"))
                body = json.loads(self.rfile.read(length).decode("utf-8")) if length else {}
                captured.append(("POST", self.path, body))
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps({"character_id": "101", "character_name": "Pilot01", "alerts": []}).encode("utf-8"))

            def do_PUT(self):
                length = int(self.headers.get("Content-Length", "0"))
                body = json.loads(self.rfile.read(length).decode("utf-8")) if length else {}
                captured.append(("PUT", self.path, body))
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(json.dumps({"character_id": "101", "auto_steer": body.get("auto_steer")}).encode("utf-8"))

        srv = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        t = threading.Thread(target=srv.serve_forever, daemon=True)
        t.start()
        base = f"http://127.0.0.1:{srv.server_port}"
        try:
            parser = alerts_cli.build_parser()
            for argv in (
                ["status", "--character", "Pilot01", "--api", base, "--json"],
                ["ack", "--character", "Pilot01", "--hazard", "combat", "--ttl", "120", "--note", "Fighting", "--api", base, "--json"],
                ["release", "--character", "Pilot01", "--hazard", "combat", "--api", base, "--json"],
                ["config", "--character", "Pilot01", "--auto-steer", "off", "--api", base, "--json"],
            ):
                args = parser.parse_args(argv)
                self.assertEqual(args.func(args), 0)
        finally:
            srv.shutdown()
            srv.server_close()

        self.assertEqual(captured[0][0], "GET")
        self.assertEqual(captured[1], ("POST", "/api/characters/Pilot01/alerts/ack", {"hazard": "combat", "ttl_seconds": 120, "by": "agent", "note": "Fighting"}))
        self.assertEqual(captured[2], ("POST", "/api/characters/Pilot01/alerts/release", {"hazard": "combat"}))
        self.assertEqual(captured[3], ("PUT", "/api/characters/Pilot01/alerts/settings", {"auto_steer": False}))


if __name__ == "__main__":
    unittest.main()
