import { ApiProperty, ApiPropertyOptional } from '@nestjs/swagger';
import {
  IsEnum,
  IsInt,
  IsOptional,
  IsString,
  Min,
  MinLength,
} from 'class-validator';
import { OrderStatus } from './order-status.enum';

export class CreateOrderDto {
  /** Human-readable reference for the order. */
  @ApiProperty({
    description: 'Customer-facing order reference',
    example: 'ORD-2024-0001',
  })
  @IsString()
  @MinLength(3)
  reference: string;

  /** Identifier of the product being ordered. */
  @ApiProperty({
    description: 'Product identifier',
    example: 'prod_123',
  })
  @IsString()
  productId: string;

  /** Quantity of items in the order. */
  @ApiProperty({
    description: 'Number of units ordered',
    example: 2,
  })
  @IsInt()
  @Min(1)
  quantity: number;

  @ApiPropertyOptional({
    description: 'Initial status of the order',
    example: 'pending',
  })
  @IsOptional()
  @IsEnum(OrderStatus)
  status?: OrderStatus;

  @ApiPropertyOptional({
    description: 'Free-form note attached to the order',
  })
  @IsOptional()
  @IsString()
  note?: string;
}
