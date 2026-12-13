export interface Shape {
  area(): number
}

export class Circle implements Shape {
  constructor(public radius: number) {}

  area(): number {
    return Math.PI * this.radius * this.radius
  }

  scale(by: number): Circle
  scale(by: string): Circle
  scale(by: number | string): Circle {
    return new Circle(this.radius * Number(by))
  }
}

export const total = (shapes: Shape[]): number =>
  shapes.reduce((sum, s) => sum + s.area(), 0)

export enum Unit {
  Metre,
  Foot,
}

export namespace Geometry {
  export function origin(): number {
    return 0
  }
}
