-- Every order a customer placed.
CREATE TABLE orders (
    id    TEXT PRIMARY KEY,
    cents INTEGER NOT NULL
);

CREATE INDEX orders_by_price ON orders (cents);
