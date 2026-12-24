"""Keep routine invoice notification details out of Bitcart service logs."""


def rule(services, settings):
    if not services.get("iptvos-pay"):
        return
    for name in ("backend", "worker"):
        if services.get(name):
            env = services[name].setdefault("environment", {})
            if str(env.get("LOG_LEVEL", "")).upper() not in {"ERROR", "CRITICAL"}:
                env["LOG_LEVEL"] = "WARNING"
