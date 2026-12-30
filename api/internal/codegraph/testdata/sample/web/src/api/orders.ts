export interface Order {
  id: string
  cents: number
}

/** Asks the API for the customer's orders. */
export async function fetchOrders(): Promise<Order[]> {
  const res = await fetch('/orders')
  return res.json()
}
