import React from 'react';
import { fireEvent, render, screen } from '@testing-library/react';
import { limitError, parseLimit, RequestLimits } from './RequestLimits';

describe('limitError (HTTP-NFR-01, HTTP-NFR-02)', () => {
  it.each([
    [undefined, undefined],
    [1, undefined],
    [120, undefined],
    [0, 'Enter a whole number of seconds from 1 to 120'],
    [121, 'Enter a whole number of seconds from 1 to 120'],
    [2.5, 'Enter a whole number of seconds from 1 to 120'],
    [NaN, 'Enter a whole number of seconds from 1 to 120'],
  ])('%p -> %p', (value, want) => {
    expect(limitError(value, 120, 'seconds')).toBe(want);
  });
});

describe('parseLimit', () => {
  it('clears the setting for empty input and parses numbers', () => {
    expect(parseLimit('')).toBeUndefined();
    expect(parseLimit('  ')).toBeUndefined();
    expect(parseLimit('45')).toBe(45);
  });
});

describe('RequestLimits', () => {
  it('shows defaults as placeholders and reports changes as numbers', () => {
    const onChange = jest.fn();
    render(<RequestLimits jsonData={{}} onChange={onChange} />);
    const timeout = screen.getByTestId('entire-config-timeout');
    expect(timeout).toHaveAttribute('placeholder', '30');
    expect(screen.getByTestId('entire-config-responseLimitMiB')).toHaveAttribute('placeholder', '20');

    fireEvent.change(timeout, { target: { value: '60' } });
    expect(onChange).toHaveBeenCalledWith({ timeout: 60 });
  });

  it('flags values the backend would refuse', () => {
    render(<RequestLimits jsonData={{ timeout: 500, responseLimitMiB: 50 }} onChange={jest.fn()} />);
    expect(screen.getByText('Enter a whole number of seconds from 1 to 120')).toBeInTheDocument();
    expect(screen.getByText('Enter a whole number of MiB from 1 to 20')).toBeInTheDocument();
  });

  it('limits statements and rows for sql connections (SQL-NFR-02)', () => {
    const onChange = jest.fn();
    render(<RequestLimits jsonData={{ rowLimit: 2_000_000 }} onChange={onChange} sql />);
    expect(screen.getByText('Statement timeout')).toBeInTheDocument();
    expect(screen.queryByTestId('entire-config-responseLimitMiB')).not.toBeInTheDocument();
    const rows = screen.getByTestId('entire-config-rowLimit');
    expect(rows).toHaveAttribute('placeholder', '100000');
    expect(screen.getByText('Enter a whole number of rows from 1 to 1000000')).toBeInTheDocument();

    fireEvent.change(rows, { target: { value: '500' } });
    expect(onChange).toHaveBeenCalledWith({ rowLimit: 500 });
  });
});
