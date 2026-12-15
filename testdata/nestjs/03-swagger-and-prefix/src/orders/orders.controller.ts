import {
  Body,
  Controller,
  Delete,
  Get,
  Param,
  Post,
  Query,
  UseGuards,
  Version,
} from '@nestjs/common';
import {
  ApiBearerAuth,
  ApiBody,
  ApiOperation,
  ApiQuery,
  ApiTags,
} from '@nestjs/swagger';
import { CreateOrderDto } from './create-order.dto';
import { OrderStatus } from './order-status.enum';
import { JwtAuthGuard } from './jwt-auth.guard';

@ApiTags('orders')
@ApiBearerAuth()
@UseGuards(JwtAuthGuard)
@Controller('orders')
export class OrdersController {
  @Get()
  @ApiOperation({
    summary: 'List all orders',
    description: 'Returns a paginated list of customer orders.',
  })
  @ApiQuery({ name: 'status', required: false, enum: OrderStatus })
  @ApiQuery({ name: 'limit', required: false, type: Number })
  findAll(
    @Query('status') status?: OrderStatus,
    @Query('limit') limit?: number,
  ) {
    return { status, limit };
  }

  /**
   * List orders using the v2 response shape.
   */
  @Version('2')
  @Get()
  findAllV2(@Query('limit') limit?: number) {
    return { limit };
  }

  /**
   * Fetch a single order by its identifier.
   */
  @Get(':orderId')
  findOne(@Param('orderId') orderId: string) {
    return { orderId };
  }

  @Post()
  @ApiOperation({
    summary: 'Create order',
    description: 'Creates a new order for the authenticated user.',
  })
  @ApiBody({ type: CreateOrderDto })
  create(@Body() dto: CreateOrderDto) {
    return dto;
  }

  @Delete(':orderId')
  remove(@Param('orderId') orderId: string) {
    return { orderId };
  }
}
