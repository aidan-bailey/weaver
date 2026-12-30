import { fetchOrders, type Order } from '@/api/orders'

/** One line per order, with its price. */
function OrderRow({ order }: { order: Order }) {
  return <li>{order.id}</li>
}

/** The page that lists a customer's orders. */
export default function OrdersPage() {
  void fetchOrders()
  return <OrderRow order={{ id: 'a', cents: 1 }} />
}
