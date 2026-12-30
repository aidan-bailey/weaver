"""Prints the shop's daily report."""


def read_orders(path):
    """Reads the orders of one day from a file."""
    with open(path) as f:
        return f.read().splitlines()


def daily_report(path):
    """Counts the orders of one day."""
    return len(read_orders(path))
